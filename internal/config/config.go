package config

import (
	"fmt"
	"io"
	"os"

	"go.yaml.in/yaml/v3"
)

func Load(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("config %s must contain one YAML document", path)
	}
	return nil
}

func Override(value *string, key string) {
	if override, set := os.LookupEnv(key); set {
		*value = override
	}
}
