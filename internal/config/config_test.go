package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileThenEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	os.WriteFile(path, []byte("# comment\nkey = vd_file\non_error = human\nconnections = 4\n"), 0o600)
	t.Setenv("VOICEMAILDETECTOR_KEY", "vd_env")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Key != "vd_env" || c.OnError != "HUMAN" || c.Connections != 4 || c.API != Default().API {
		t.Fatalf("config = %+v", c)
	}
}

func TestMissingFileUsesDefaults(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none"))
	if err != nil || c != Default() {
		t.Fatalf("config = %+v, err = %v", c, err)
	}
}

func TestRejectsUnknownAndBadValues(t *testing.T) {
	for _, body := range []string{"colour = blue\n", "on_error = maybe\n", "decision_timeout_ms = 50\n", "decision_timeout_ms = 2000\n", "connections = many\n"} {
		path := filepath.Join(t.TempDir(), "config")
		os.WriteFile(path, []byte(body), 0o600)
		if _, err := Load(path); err == nil {
			t.Errorf("%q accepted", body)
		}
	}
}
