package settingsapi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"html/template"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

//go:embed web/settings.html
var pageHTML string

//go:embed web/settings.css
var pageCSS string

//go:embed web/settings.js
var pageJS string

var pageTemplate = template.Must(template.New("settings").Parse(pageHTML))

// field [Private]: one setting on the page.
type field struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Code    any      `json:"code"` // value from main.go, null = empty
	Value   any      `json:"value"`
	Set     bool     `json:"set"` // the file has it
	Note    string   `json:"note"`
	Online  any      `json:"online"`  // value online, null = the same
	Choices []string `json:"choices"` // from a comment like "auto" (default) | "dark"
}

// group [Private]: one module on the page.
type group struct {
	Name   string   `json:"name"`
	Fields []field  `json:"fields"`
	Go     []string `json:"go"`     // set in main.go
	Secret []string `json:"secret"` // set in .env
}

var (
	choice     = regexp.MustCompile(`"([^"\s]+)"`)
	choiceNote = regexp.MustCompile(`^"[^"\s]+"( \([^)]*\))?( \| "[^"\s]+"( \([^)]*\))?)+`)
)

// choices [Private]: the values in a comment like "auto" (default) | "light" | "dark".
func choices(note string) (names []string) {
	for _, one := range choice.FindAllStringSubmatch(choiceNote.FindString(note), -1) {
		names = append(names, one[1])
	}
	return names
}

// mount [Private]: adds the page.
func (m *Module) mount() error {
	c := m.config
	if !m.dev() {
		return nil
	}
	if c.Router == nil {
		return errors.New("settings-api: Router is required with Dev")
	}
	guard := func(g *gin.Context) {
		if !c.Allow(g) || http.NewCrossOriginProtection().Check(g.Request) != nil {
			g.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "the settings are only for the developer"})
		}
	}
	c.Router.GET(c.Prefix, guard, m.handlePage)
	c.Router.POST(c.Prefix, guard, m.handleSave)
	return nil
}

// local [Private]: allows a browser on this computer, not behind a proxy and not with the name of another site.
func local(c *gin.Context) bool {
	for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "CF-Connecting-IP"} {
		if c.GetHeader(name) != "" {
			return false
		}
	}
	loopback := func(address string) bool {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			host = strings.Trim(address, "[]")
		}
		ip := net.ParseIP(host)
		return host == "localhost" || ip != nil && ip.IsLoopback()
	}
	return loopback(c.Request.RemoteAddr) && loopback(c.Request.Host)
}

// groups [Private]: all modules with the values of the file.
func (m *Module) groups(values Values) []group {
	notes, out := m.notes(), []group{}
	for _, u := range m.read {
		g, t := group{Name: u.name, Fields: []field{}}, u.code.Type()
		for f := range fields(t) {
			kind := kindOf(f)
			note := notes[typeID(t)+"."+f.Name]
			switch {
			case strings.Contains(note, "Deprecated:"):
			case secretName.MatchString(f.Name):
				g.Secret = append(g.Secret, f.Name)
			case kind == "" || len(u.only) > 0 && !slices.Contains(u.only, f.Name):
				g.Go = append(g.Go, f.Name)
			default:
				one := field{Name: f.Name, Kind: kind, Note: note}
				if v := u.code.FieldByIndex(f.Index); !v.IsZero() {
					if one.Code = v.Interface(); kind == "time" {
						one.Code = v.Interface().(time.Duration).String()
					}
				}
				if raw, ok := values[u.name][f.Name]; ok {
					one.Value, one.Set = raw, true
				}
				if raw, ok := m.online[u.name][f.Name]; ok {
					one.Online = raw
				}
				if kind == "text" {
					one.Choices = choices(note)
				}
				g.Fields = append(g.Fields, one)
			}
		}
		out = append(out, g)
	}
	return out
}

// handlePage [Route]: GET /settings-dev
func (m *Module) handlePage(c *gin.Context) {
	content, err := m.content()
	var values Values
	if err == nil {
		values, _, err = parse(content)
	}
	if err != nil {
		c.String(http.StatusInternalServerError, "%s: %v", m.config.File, err)
		return
	}
	var out bytes.Buffer
	if err := pageTemplate.Execute(&out, gin.H{"CSS": template.CSS(pageCSS), "JS": template.JS(pageJS), "File": m.config.File, "Data": gin.H{
		"modules": m.groups(values), "version": version(content), "started": m.started,
	}}); err != nil {
		c.String(http.StatusInternalServerError, "%v", err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Security-Policy", "frame-ancestors 'self'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", out.Bytes())
}

// handleSave [Route]: POST /settings-dev
func (m *Module) handleSave(c *gin.Context) {
	var in struct {
		Version string `json:"version"`
		Values  Values `json:"values"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	saved, err := m.Save(in.Values, in.Version)
	switch {
	case errors.Is(err, ErrChanged):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case err != nil:
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"version": saved})
	}
}

// typeID [Private]: "github.com/x/pay-api.Config"
func typeID(t reflect.Type) string { return t.PkgPath() + "." + t.Name() }

// readNotes [Private]: finds the comments of the Config fields in the code; without Go or the code there are none.
func (m *Module) readNotes() map[string]string {
	notes := map[string]string{}
	args := []string{"list", "-f", "{{.ImportPath}}\t{{.Dir}}"}
	for _, u := range m.read {
		if path := u.code.Type().PkgPath(); path != "main" && !slices.Contains(args, path) {
			args = append(args, path)
		}
	}
	if len(args) == 3 {
		return notes
	}
	out, _ := exec.Command("go", args...).Output()
	for line := range strings.Lines(string(out)) {
		path, dir, _ := strings.Cut(strings.TrimSpace(line), "\t")
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, name := range files {
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil || strings.HasSuffix(name, "_test.go") {
				continue
			}
			ast.Inspect(file, func(n ast.Node) bool {
				spec, ok := n.(*ast.TypeSpec)
				if !ok {
					return true
				}
				if s, ok := spec.Type.(*ast.StructType); ok {
					for _, f := range s.Fields.List {
						for _, id := range f.Names {
							notes[path+"."+spec.Name.Name+"."+id.Name] = strings.TrimPrefix(strings.Join(strings.Fields(f.Doc.Text()+" "+f.Comment.Text()), " "), id.Name+": ")
						}
					}
				}
				return false
			})
		}
	}
	return notes
}
