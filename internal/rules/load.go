package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// LoadFile reads and compiles a rule document. JSON and YAML are both accepted;
// the format is chosen by file extension, defaulting to YAML.
func LoadFile(path string) (*Set, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading rules %q: %w", path, err)
	}
	var f File
	if filepath.Ext(path) == ".json" {
		err = json.Unmarshal(b, &f)
	} else {
		err = yaml.Unmarshal(b, &f)
	}
	if err != nil {
		return nil, fmt.Errorf("parsing rules %q: %w", path, err)
	}
	return Compile(&f)
}
