package settingsapi

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type shop struct {
	Router     gin.IRouter
	Title      string
	Dialect    string
	UsersTable string
	Fee        int
	Small      uint8
	Rate       float64
	Open       bool
	Every      time.Duration
	Staff      []string
	Texts      map[string]string
	OnSale     func()
	APIKey     string
	hidden     string
}

func file(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRead(t *testing.T) {
	m := New(Config{File: file(t, `{"shop": {"Title": "Sok", "Fee": 0, "Rate": 1.5, "Open": true, "Every": "90m", "Staff": ["Ann"], "Texts": {"Save": "OK"}}}`)})
	cfg := shop{Title: "from code", Fee: 5, Small: 7, OnSale: func() {}, APIKey: "k"}
	if err := m.Read("shop", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Title != "Sok" || cfg.Fee != 0 || cfg.Small != 7 || cfg.Rate != 1.5 || !cfg.Open || cfg.Every != 90*time.Minute || cfg.Staff[0] != "Ann" || cfg.Texts["Save"] != "OK" || cfg.OnSale == nil || cfg.APIKey != "k" {
		t.Errorf("%+v", cfg)
	}
	if err := m.Init(); err != nil {
		t.Error(err)
	}
	if m.Read("shop", &cfg) == nil || m.Read("other", cfg) == nil || m.Read("other", (*shop)(nil)) == nil {
		t.Error("the same name two times, or no pointer, works")
	}
}

func TestMistakes(t *testing.T) {
	for content, want := range map[string]string{
		`{"shop": {"Titel": "x"}}`:      `no setting "Titel", it has: Title, Fee`,
		`{"shop": {"hidden": "x"}}`:     "no setting",
		`{"shop": {"Fee": "5"}}`:        "a number, like 30",
		`{"shop": {"Fee": 1.5}}`:        "a number",
		`{"shop": {"Small": 300}}`:      "a number",
		`{"shop": {"Every": 5}}`:        `a time, like "24h"`,
		`{"shop": {"Title": null}}`:     "a text",
		`{"shop": {"OnSale": "x"}}`:     "only be set in Go",
		`{"shop": {"Dialect": "x"}}`:    "only be set in Go",
		`{"shop": {"UsersTable": "x"}}`: "only be set in Go",
		`{"shop": {"APIKey": "x"}}`:     "put it in .env",
		`{"shpo": {"Title": "x"}}`:      `does not read "shpo", it reads: shop`,
		`{"shop": {"Title": "x"}`:       "unexpected EOF",
		`{"shop": {"Title": "x"}} yes`:  "after the last }",
	} {
		m, cfg := New(Config{File: file(t, content)}), shop{Title: "old"}
		err := m.Read("shop", &cfg)
		if err == nil {
			err = m.Init()
		} else if cfg.Title != "old" {
			t.Errorf("%s: changed the Config", content)
		}
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "app.config") {
			t.Errorf("%s: %v, want %s", content, err, want)
		}
	}
}

func TestFileOrBuilt(t *testing.T) {
	path := file(t, `{"shop": {"Title": "file"}}`)
	for _, c := range []struct {
		config Config
		want   string
	}{
		{Config{File: path, Built: []byte(`{"shop": {"Title": "built"}}`)}, "built"},
		{Config{File: path, Built: []byte(`{"shop": {"Title": "built"}}`), Dev: true}, "file"},
		{Config{File: path}, "file"},
		{Config{File: path + ".none"}, "code"},
		{Config{File: path + ".none", Built: []byte(`{"shop": {"Title": "built"}}`), Dev: true}, "built"},
	} {
		cfg := shop{Title: "code"}
		if err := New(c.config).Read("shop", &cfg); err != nil || cfg.Title != c.want {
			t.Errorf("%s, want %s: %v", cfg.Title, c.want, err)
		}
	}
}

func TestPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	path := file(t, `{"shop": {"Title": "Sok"}}`)
	open := func(config Config) (*gin.Engine, *Module) {
		r := gin.New()
		config.Router, config.File = r, path
		m := New(config)
		cfg, own := shop{Fee: 5, APIKey: "very-secret"}, Config{Prefix: "/x"}
		if err := errors.Join(m.Read("shop", &cfg), m.Read("settings", &own), m.Init()); err != nil {
			t.Fatal(err)
		}
		return r, m
	}
	do := func(r http.Handler, method, body string, change func(*http.Request)) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, "http://localhost:8080/settings-dev", strings.NewReader(body))
		q.RemoteAddr = "127.0.0.1:1"
		if change != nil {
			change(q)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	r, m := open(Config{Dev: true})
	page := do(r, "GET", "", nil).Body.String()
	for _, want := range []string{`"value":"Sok"`, `"code":5`, `"go":["Router","Dialect","UsersTable","OnSale"]`, `"secret":["APIKey"]`, "who can open the page"} {
		if want == "who can open the page" {
			want = `/settings-dev\" (default)`
		}
		if !strings.Contains(page, want) {
			t.Errorf("page without %s", want)
		}
	}
	if strings.Contains(page, "very-secret") {
		t.Error("the page shows a secret")
	}
	for name, change := range map[string]func(*http.Request){
		"other computer": func(q *http.Request) { q.RemoteAddr = "192.0.2.1:1" },
		"proxy":          func(q *http.Request) { q.Header.Set("X-Forwarded-For", "127.0.0.1") },
		"other name":     func(q *http.Request) { q.Host = "evil.example" },
		"other site":     func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		if w := do(r, "POST", `{}`, change); w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	at := `{"version": "` + m.started + `", "values": `
	for body, code := range map[string]int{at + `{"shop": {"Fee": "x"}}}`: 400, at + `{"no": {}}}`: 400, at + `{"shop": {"APIKey": "x"}}}`: 400, `{"version": "old", "values": {}}`: 409, `{`: 400} {
		if w := do(r, "POST", body, nil); w.Code != code {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := do(r, "POST", at+`{"shop": {"Fee": 9, "Title": "A & <B>"}, "settings": {}}}`, nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	content, _ := os.ReadFile(path)
	if want := "{\n  \"shop\": {\n    \"Fee\": 9,\n    \"Title\": \"A & <B>\"\n  }\n}\n"; string(content) != want {
		t.Errorf("%s", content)
	}
	if w := do(r, "POST", at+`{}}`, nil); w.Code != 409 {
		t.Error("an old page writes over the new file: ", w.Code)
	}
	if r, _ := open(Config{}); do(r, "GET", "", nil).Code != 404 {
		t.Error("a page without Dev")
	}
	gin.SetMode(gin.ReleaseMode)
	defer gin.SetMode(gin.TestMode)
	if r, _ := open(Config{Dev: true}); do(r, "GET", "", nil).Code != 404 {
		t.Error("a page online")
	}
}

func TestOnly(t *testing.T) {
	m, cfg := New(Config{File: file(t, `{"shop": {"Fee": 5}}`)}), shop{}
	if err := m.Read("shop", &cfg, "Title"); err == nil || !strings.Contains(err.Error(), "Fee can only be set in Go") {
		t.Error(err)
	}
	if err := m.Read("shop", &cfg, "Fee", "Title"); err != nil || cfg.Fee != 5 {
		t.Error(cfg.Fee, err)
	}
	if _, err := m.Save(Values{"shop": {"Open": []byte("true")}}, m.started); err == nil {
		t.Error("the page saves a setting that the app does not offer")
	}
	if err := m.Read("other", &cfg, "Feee"); err == nil {
		t.Error("a wrong name in Read works")
	}
}

type choosy struct {
	Theme string // "auto" (default) | "light" | "dark"
	Mark  string // "/x", like "a" | "b"
	Token string
}

func TestOnline(t *testing.T) {
	const content = `{"shop": {"Title": "Test", "Fee": 1}, "online": {"shop": {"Title": "Real"}}}`
	for dev, want := range map[bool]string{true: "Test", false: "Real"} {
		m, cfg := New(Config{Router: gin.New(), File: file(t, content), Dev: dev}), shop{}
		if err := errors.Join(m.Read("shop", &cfg), m.Init()); err != nil || cfg.Title != want || cfg.Fee != 1 {
			t.Error(dev, cfg.Title, cfg.Fee, err)
		}
	}
	for wrong, want := range map[string]string{
		`{"online": {"shop": {"Titel": "x"}}}`:  "online: shop has no setting",
		`{"online": {"shop": "x"}}`:             "needs its settings",
		`{"online": {"shop": {"APIKey": "x"}}}`: "is a secret",
		`{"online": {"other": {}}}`:             "does not read \"other\"",
	} {
		m, cfg := New(Config{Router: gin.New(), File: file(t, wrong), Dev: true}), shop{}
		err := m.Read("shop", &cfg)
		if err == nil {
			err = m.Init()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Error(wrong, err)
		}
	}
	path := file(t, content)
	m, cfg := New(Config{Router: gin.New(), File: path, Dev: true}), shop{}
	if err := m.Read("shop", &cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Save(Values{"shop": {"Fee": []byte("9")}}, m.started); err != nil {
		t.Fatal(err)
	}
	next, saved := New(Config{File: path}), shop{}
	if err := next.Read("shop", &saved); err != nil || saved.Title != "Real" || saved.Fee != 9 {
		t.Errorf("a save lost the online part: %+v %v", saved, err)
	}
}

func TestPrint(t *testing.T) {
	m := New(Config{File: file(t, `{"choosy": {"Theme": "dark"}, "online": {"choosy": {"Theme": "light"}}}`)})
	cfg := choosy{Token: "very-secret"}
	if err := m.Read("choosy", &cfg); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := m.Print(&out); err != nil || !strings.Contains(out.String(), `Theme  "dark", online "light"`) || strings.Contains(out.String(), "secret") {
		t.Error(out.String(), err)
	}
	if got := choices(`"auto" (default) | "light" | "dark"`); strings.Join(got, " ") != "auto light dark" {
		t.Error(got)
	}
	for _, note := range []string{`"/api/files", like "a" | "b"`, `"USD" (default), prices in cents; "KHR" in riel`, ""} {
		if got := choices(note); got != nil {
			t.Error(note, got)
		}
	}
}
