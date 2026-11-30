package main

import "testing"

func TestConfigSaved(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	c, known := loadConfig()
	if known || !c.Hardcore {
		t.Fatalf("first run: known=%v hardcore=%v (hardcore must be the default)", known, c.Hardcore)
	}
	c.Name, c.Server, c.Room, c.Hardcore, c.Warned = "Flo", "10.0.0.2:7777", "Cave", false, true
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	got, known := loadConfig()
	if !known || got != c {
		t.Fatalf("got %+v known=%v, want %+v", got, known, c)
	}
}
