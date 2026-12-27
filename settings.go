// Package settingsapi:
//
//	settings := settingsapi.New(settingsapi.Config{Router: r, Dev: dev})
//	cfg := bookingapi.Config{Router: r, Auth: auth, DB: db.DB}
//	err := settings.Read("booking-api", &cfg) // the rest from app.config
//	err = settings.Init()                     // after the last Read
//
// Routes: GET /settings-dev  POST /settings-dev, only with Dev
// Custom: Config{File: "my.config", Built: embedded, Prefix: "/my-settings"}
package settingsapi

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// Config [Public]: settings.
type Config struct {
	Router gin.IRouter               // required with Dev
	File   string                    // "app.config" (default)
	Built  []byte                    // the file inside the program, from go:embed; used without Dev, or without a file
	Dev    bool                      // true = the page on this computer; false (default) or GIN_MODE=release = no route
	Prefix string                    // "/settings-dev" (default)
	Allow  func(c *gin.Context) bool // who can open the page; this computer only (default)
}

// Values [Public]: the file: module -> setting -> value.
type Values map[string]map[string]json.RawMessage

// Module [Public]: reads the settings of all modules from one file.
type Module struct {
	config  Config
	mu      sync.Mutex
	started string // version of the file this app runs with
	values  Values
	online  Values // the part "online" of the file
	err     error
	read    []used
	notes   func() map[string]string
}

// used [Private]: one Config that was read; code = its values before the file.
type used struct {
	name string
	code reflect.Value
	only []string // settings that can be changed, all when empty
}

// ErrChanged [Public]: the file was changed by somebody else.
var ErrChanged = errors.New("app.config was changed by somebody else, reload the page")

// secretName [Private]: fields that belong in .env.
var secretName = regexp.MustCompile(`(Password|Secret|Token|Keys?|DSN)$`)

// databaseName [Private]: fields that belong to the database; another table looks like lost data.
var databaseName = regexp.MustCompile(`^(Dialect|TablePrefix|\w*Table)$`)

// New [Public]: reads the file; Read and Init return its mistakes.
func New(config Config) *Module {
	config.File = cmp.Or(config.File, "app.config")
	config.Prefix = cmp.Or(config.Prefix, "/settings-dev")
	if config.Allow == nil {
		config.Allow = local
	}
	m := &Module{config: config}
	content := config.Built
	if config.Dev || content == nil {
		content, m.err = m.content()
	}
	if m.err == nil {
		m.values, m.online, m.err = parse(content)
	}
	if m.err != nil {
		m.err = fmt.Errorf("settings-api: %s: %w", config.File, m.err)
	}
	m.started = version(content)
	m.notes = sync.OnceValue(m.readNotes)
	return m
}

// Read [Public]: puts the values of the file into a Config; only = the settings that can be changed, without it all.
func (m *Module) Read(name string, target any, only ...string) error {
	if m.err != nil {
		return m.err
	}
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("settings-api: %s: give a pointer, like Read(%q, &cfg)", name, name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.ContainsFunc(m.read, func(u used) bool { return u.name == name }) {
		return fmt.Errorf("settings-api: %q is read two times, take another name, like %q", name, name+"/2")
	}
	code := reflect.New(v.Elem().Type()).Elem()
	code.Set(v.Elem())
	next := reflect.New(code.Type()).Elem()
	next.Set(code)
	for _, setting := range only {
		if !slices.Contains(settable(code.Type(), nil), setting) {
			return fmt.Errorf("settings-api: %s: %q in Read is not a setting", name, setting)
		}
	}
	if err := apply(name, next, only, m.values[name]); err != nil {
		return fmt.Errorf("settings-api: %s: %w", m.config.File, err)
	}
	// also checked on this computer, so a mistake does not wait until the app is online
	online := reflect.New(code.Type()).Elem()
	online.Set(next)
	if err := apply(name, online, only, m.online[name]); err != nil {
		return fmt.Errorf("settings-api: %s: %s: %w", m.config.File, onlineName, err)
	}
	if !m.dev() {
		next = online
	}
	m.read = append(m.read, used{name, code, only})
	v.Elem().Set(next)
	return nil
}

// Init [Public]: checks that the app uses every name in the file, and mounts the page if Dev is true.
func (m *Module) Init() error {
	if m.err != nil {
		return m.err
	}
	for _, name := range append(slices.Sorted(maps.Keys(m.values)), slices.Sorted(maps.Keys(m.online))...) {
		if !slices.ContainsFunc(m.read, func(u used) bool { return u.name == name }) {
			return fmt.Errorf("settings-api: %s: this app does not read %q, it reads: %s", m.config.File, name, strings.Join(m.names(), ", "))
		}
	}
	return m.mount()
}

// Save [Public]: checks the values and writes the file; the app takes them at the next start.
func (m *Module) Save(values Values, from string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	clean := map[string]any{}
	for name, fields := range values {
		at := slices.IndexFunc(m.read, func(u used) bool { return u.name == name })
		if at < 0 {
			return "", fmt.Errorf("this app does not read %q", name)
		}
		test := reflect.New(m.read[at].code.Type()).Elem()
		if err := apply(name, test, m.read[at].only, fields); err != nil {
			return "", err
		}
		if len(fields) > 0 {
			clean[name] = fields
		}
	}
	old, err := m.content()
	if err != nil {
		return "", err
	}
	if version(old) != from {
		return "", ErrChanged
	}
	// the page does not change the part "online"
	_, online, err := parse(old)
	if err != nil {
		return "", err
	}
	if len(online) > 0 {
		clean[onlineName] = online
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(clean); err != nil {
		return "", err
	}
	// a full disk must not leave half a file
	next := m.config.File + ".new"
	if err := os.WriteFile(next, out.Bytes(), 0o644); err != nil {
		return "", err
	}
	return version(out.Bytes()), os.Rename(next, m.config.File)
}

// content [Private]: the file, or the one inside the program.
func (m *Module) content() ([]byte, error) {
	content, err := os.ReadFile(m.config.File)
	if errors.Is(err, fs.ErrNotExist) {
		return m.config.Built, nil
	}
	return content, err
}

// names [Private]: the names this app reads.
func (m *Module) names() (names []string) {
	for _, u := range m.read {
		names = append(names, u.name)
	}
	return names
}

// onlineName [Private]: the part of the file with values that win when the app is online.
const onlineName = "online"

// dev [Private]: true on the computer of the developer.
func (m *Module) dev() bool { return m.config.Dev && gin.Mode() != gin.ReleaseMode }

// parse [Private]: reads the text of the file: the values, and the ones for online.
func parse(content []byte) (values, online Values, err error) {
	values, online = Values{}, Values{}
	if len(bytes.TrimSpace(content)) == 0 {
		return values, online, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	if err := decoder.Decode(&values); err != nil {
		return nil, nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, nil, errors.New("there is text after the last }")
	}
	for name, raw := range values[onlineName] {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, nil, fmt.Errorf(`online: %q needs its settings, like {"online": {"file-ui": {"Title": "My files"}}}`, name)
		}
		online[name] = fields
	}
	delete(values, onlineName)
	return values, online, nil
}

// version [Private]: changes with the content.
func version(content []byte) string {
	sum := sha256.Sum256(bytes.TrimSpace(content))
	return hex.EncodeToString(sum[:8])
}

var durationType = reflect.TypeFor[time.Duration]()

// kindOf [Private]: how a field is written: "text", "number", "bool", "time", "list", "words"; "" = only in Go.
func kindOf(f reflect.StructField) string {
	t := f.Type
	switch {
	case databaseName.MatchString(f.Name):
		return ""
	case t == durationType:
		return "time"
	case t.Kind() == reflect.String:
		return "text"
	case t.Kind() == reflect.Bool:
		return "bool"
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64, t.Kind() == reflect.Float32, t.Kind() == reflect.Float64:
		return "number"
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String:
		return "list"
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.String:
		return "words"
	}
	return ""
}

// apply [Private]: writes values into a Config.
func apply(name string, config reflect.Value, only []string, values map[string]json.RawMessage) error {
	for _, key := range slices.Sorted(maps.Keys(values)) {
		field, ok := config.Type().FieldByName(key)
		if !ok || !field.IsExported() || field.Anonymous || len(field.Index) != 1 {
			return fmt.Errorf("%s has no setting %q, it has: %s", name, key, strings.Join(settable(config.Type(), only), ", "))
		}
		if secretName.MatchString(key) {
			return fmt.Errorf("%s: %s is a secret, put it in .env", name, key)
		}
		kind, raw, target := kindOf(field), values[key], reflect.New(field.Type)
		if kind == "" || len(only) > 0 && !slices.Contains(only, key) {
			return fmt.Errorf("%s: %s can only be set in Go", name, key)
		}
		var err error
		if string(bytes.TrimSpace(raw)) == "null" {
			err = errors.New("null is not a value, delete the line")
		} else if kind == "time" {
			var text string
			if err = json.Unmarshal(raw, &text); err == nil {
				var d time.Duration
				d, err = time.ParseDuration(text)
				target.Elem().SetInt(int64(d))
			}
		} else {
			err = json.Unmarshal(raw, target.Interface())
		}
		if err != nil {
			return fmt.Errorf("%s: %s needs %s, not %s", name, key, examples[kind], raw)
		}
		config.FieldByIndex(field.Index).Set(target.Elem())
	}
	return nil
}

var examples = map[string]string{"text": `a text, like "My shop"`, "number": "a number, like 30", "bool": "true or false", "time": `a time, like "24h" or "10m"`, "list": `a list, like ["a", "b"]`, "words": `pairs, like {"Save": "OK"}`}

// settable [Private]: names of the settings that can be in the file.
func settable(t reflect.Type, only []string) (names []string) {
	for field := range fields(t) {
		if kindOf(field) != "" && !secretName.MatchString(field.Name) && (len(only) == 0 || slices.Contains(only, field.Name)) {
			names = append(names, field.Name)
		}
	}
	return names
}

// fields [Private]: the public fields of a Config.
func fields(t reflect.Type) func(func(reflect.StructField) bool) {
	return func(yield func(reflect.StructField) bool) {
		for i := range t.NumField() {
			if f := t.Field(i); f.IsExported() && !f.Anonymous && !yield(f) {
				return
			}
		}
	}
}
