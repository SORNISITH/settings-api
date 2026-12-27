package settingsapi

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"text/tabwriter"
)

// Print [Public]: writes every setting of this app: name, value now, explanation; no secrets.
func (m *Module) Print(w io.Writer) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "Change them in %s, for example: {\"%s\": {...}}\n- means not set: the module takes its default.\n", m.config.File, firstOr(m.names(), "file-ui"))
	for _, g := range m.groups(m.values) {
		fmt.Fprintf(table, "\n%s\n", g.Name)
		for _, f := range g.Fields {
			value := f.Code
			if f.Set {
				value = f.Value
			}
			now := short(value)
			if f.Online != nil {
				now += ", online " + short(f.Online)
			}
			fmt.Fprintf(table, "  %s\t%s\t%s\n", f.Name, now, f.Note)
		}
	}
	return table.Flush()
}

// firstOr [Private]: the first name, or another text when there is none.
func firstOr(names []string, other string) string {
	if len(names) == 0 {
		return other
	}
	return names[0]
}

// short [Private]: a value on one line, "-" when it is not set.
func short(value any) string {
	if v := reflect.ValueOf(value); !v.IsValid() {
		return "-"
	}
	text, err := json.Marshal(value)
	if err != nil {
		return "-"
	}
	if r := []rune(string(text)); len(r) > 40 {
		return string(r[:39]) + "…"
	}
	return string(text)
}
