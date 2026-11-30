package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is what the player typed at launch, kept between runs.
type Config struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	Room     string `json:"room"`
	Hardcore bool   `json:"hardcore"`
	Spin     bool   `json:"spin"`
	Warned   bool   `json:"warned"` // the hardcore-by-default warning was shown and accepted
}

func defaultConfig() Config {
	name := os.Getenv("USER")
	if name == "" {
		name = os.Getenv("USERNAME")
	}
	if name == "" {
		name = "Joueur"
	}
	return Config{Name: name, Server: "127.0.0.1:7777", Hardcore: true, Spin: true}
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "roulette", "config.json")
}

func loadConfig() (Config, bool) {
	c := defaultConfig()
	b, err := os.ReadFile(configPath())
	if err != nil {
		return c, false
	}
	if json.Unmarshal(b, &c) != nil {
		return defaultConfig(), false
	}
	return c, true
}

func (c Config) save() error {
	p := configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(p, b, 0o644)
}
