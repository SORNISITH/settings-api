# settings-api: One settings file for all modules

**[Example](https://sornisith.github.io/example/settings-api)**

Change titles, addresses, limits and languages of all modules in one file, `app.config`, without Go code. A page on your computer shows every setting with its explanation. A wrong name or value stops the start with a clear message.

![Settings page](screenshot.png)

## Configuration

```go
settings := settingsapi.New(settingsapi.Config{Router: r, Dev: true}) // Dev: only on your computer

ui := bookingui.Config{Title: "My salon"}                       // your own defaults
cfg := bookingapi.Config{Router: r, Auth: auth, DB: db.DB}      // connections stay in Go
err := errors.Join(
	settings.Read("booking-ui", &ui), // app.config wins over the Go code
	settings.Read("booking-api", &cfg),
	settings.Init(),                  // after the last Read
)
cfg.UI = bookingui.New(ui)
err = bookingapi.New(cfg).Init()
```

`app.config`:

```json
{
  "booking-api": {"Days": 30, "MaxOpen": 3},
  "booking-ui": {"Title": "Sok Salon", "Lang": "km"}
}
```

### Config

| Field | Type | Default |
| --- | --- | --- |
| `Router` | `gin.IRouter` | required with `Dev` |
| `File` | `string` | `app.config` |
| `Built` | `[]byte` | none; the file inside the program, used without `Dev` or without a file |
| `Dev` | `bool` | `false`; `true` = the page, never with `GIN_MODE=release` |
| `Prefix` | `string` | `/settings-dev` |
| `Allow` | `func(*gin.Context) bool` | only this computer |

### What goes where

| What | Where |
| --- | --- |
| `Router` `DB` `Dialect` `Table` `Auth` `Admin` `UI`, functions | `main.go` |
| Titles, addresses, limits, languages, on/off | `app.config` |
| Passwords, keys, tokens | `.env`; the file refuses fields that end with `Password` `Secret` `Token` `Key` `Keys` `DSN` |

### How to write a value

| Go type | In the file |
| --- | --- |
| `string` | `"My shop"` |
| `int`, `float64` | `30`, `1.5` |
| `bool` | `true` |
| `time.Duration` | `"24h"`, `"10m"` |
| `[]string` | `["Ann", "Bob"]` |
| `map[string]string` | `{"Save": "OK"}` |

### Other values online

The part `online` wins when the app is online (`Dev` is `false`, or `GIN_MODE=release`). It is checked on your computer too.

```json
{
  "file-api": {"MaxFiles": 10},
  "online": {
    "file-api": {"MaxFiles": 500}
  }
}
```

## Custom

```go
//go:embed app.config
var built []byte // the settings go online inside the program

settingsapi.Config{Router: r, Built: built, Dev: os.Getenv("GIN_MODE") != "release"}
```

- Only some settings: `settings.Read("file-api", &files, "MaxSize", "MaxFiles")`; take this when your pages use its address.
- One module two times: `settings.Read("comment-ui/blog", &blog)`, `settings.Read("comment-ui/shop", &shop)`.
- Your own settings: any struct, `settings.Read("my-app", &mine)`.

## API

```go
func New(config Config) *Module
func (m *Module) Read(name string, target any, only ...string) error
func (m *Module) Init() error
func (m *Module) Print(w io.Writer) error // every setting: name, value now, explanation
func (m *Module) Save(values Values, from string) (string, error)
```

## Endpoints

| Method | Path | Returns |
| --- | --- | --- |
| `GET` | `/settings-dev` | the page |
| `POST` | `/settings-dev` | saves the file; `409` when it was changed by somebody else |

## Limits

- A field with a comment like `"auto" (default) | "light" | "dark"` is a menu on the page; the file takes other texts too.
- The page shows the part `online`, change it in the file.
- A saved value works after the app starts again.
- Lists and maps of other structs, for example `Services` or `Products`, are set in Go.
- The page shows values of the Go code in the browser, but never the ones that look like a secret.
- The explanations come from the code of the modules: they need `go` on the computer.
