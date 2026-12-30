// Demo of settings-api: go run ./example, then open http://127.0.0.1:8157
package main

import (
	_ "embed"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	settingsapi "github.com/SORNISITH/settings-api"
	themeui "github.com/SORNISITH/theme-ui"
	"github.com/gin-gonic/gin"
)

//go:embed index.html
var pageText string

var page = template.Must(template.New("page").Parse(pageText))

// demoConfig [Private]: example settings editable in app.config.
type demoConfig struct {
	Title    string
	MaxFiles int
	Dark     bool
	Timeout  time.Duration
	Tags     []string
	Words    map[string]string
}

// check [Private]: stops the demo on a setup error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	dir, err := os.MkdirTemp("", "settings-api-example-*")
	check(err)
	file := filepath.Join(dir, "app.config")
	check(os.WriteFile(file, []byte(`{"demo": {"Title": "Demo settings", "MaxFiles": 5, "Timeout": "30s", "Tags": ["one", "two"]}}`), 0o644))
	r := gin.New()
	check(themeui.New(themeui.Config{Router: r, Pick: func(c *gin.Context) themeui.Theme {
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		return theme
	}}).Init())
	r.GET("/", func(c *gin.Context) {
		if name, set := c.GetQuery("theme"); set {
			if theme, ok := themeui.Find(name); ok {
				c.SetCookie("theme", theme.Name, 0, "/", "", false, true)
			} else {
				c.SetCookie("theme", "", -1, "/", "", false, true)
			}
			c.Redirect(http.StatusSeeOther, "/")
			return
		}
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		c.Header("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(c.Writer, gin.H{"Themes": themeui.Themes, "Theme": theme}); err != nil {
			log.Print(err)
		}
	})
	settings := settingsapi.New(settingsapi.Config{Router: r, Dev: true, File: file})
	cfg := demoConfig{Title: "Default title", MaxFiles: 10, Timeout: time.Minute}
	check(settings.Read("demo", &cfg))
	check(settings.Init())
	log.Print("current demo config: ", cfg)
	check(r.Run("127.0.0.1:8157"))
}
