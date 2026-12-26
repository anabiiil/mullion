package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// The project file's marks are omitted when unset, so a config saved
// before them writes back byte for byte the same.
func TestProjectFileFieldsJSON(t *testing.T) {
	old := Site{Name: "shop", Path: "/p", Workers: []Worker{{ID: "q-1", Name: "Queue", Kind: "queue", Command: "php artisan queue:work"}}}
	out, _ := json.Marshal(old)
	if strings.Contains(string(out), "setupHash") || strings.Contains(string(out), "fromFile") {
		t.Errorf("unset marks are written: %s", out)
	}
	set := old
	set.SetupHash = "abc"
	set.Workers = []Worker{{ID: "q-1", Name: "Queue", Command: "x", FromFile: true}}
	out, _ = json.Marshal(set)
	if !strings.Contains(string(out), `"setupHash":"abc"`) || !strings.Contains(string(out), `"fromFile":true`) {
		t.Errorf("marks not written: %s", out)
	}
	var back Site
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if back.SetupHash != "abc" || !back.Workers[0].FromFile {
		t.Errorf("back = %+v", back)
	}
}
