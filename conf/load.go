package conf

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Load reads the YAML configuration file at path.
func Load(path string) (RootConf, error) {

	var root RootConf

	content, err := os.ReadFile(path)

	if err != nil {
		return root, fmt.Errorf("read the configuration: %w", err)
	}

	err = yaml.Unmarshal(content, &root)

	if err != nil {
		return RootConf{}, fmt.Errorf("parse the configuration %s: %w", path, err)
	}

	return root, nil
}
