package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(env map[string]string, args ...string) (*Config, string, error) {
	var out bytes.Buffer
	c, err := Load(args, func(k string) string { return env[k] }, &out)
	return c, out.String(), err
}

func TestV1SettingsStillWork(t *testing.T) {
	c, _, err := load(map[string]string{"API_KEY": "k", "ACCOUNT_ID": "a", "DEBUG": "true", "DEVICES": "true",
		"USERS": "false", "TUNNELS": "", "DEX": "true", "INTERFACE": "0.0.0.0", "PORT": "9999"})
	if err != nil {
		t.Fatal(err)
	}
	if c.APIKey != "k" || len(c.AccountIDs) != 1 || !c.Debug || c.Addr() != "0.0.0.0:9999" ||
		!c.Enabled("devices") || c.Enabled("users") || !c.Enabled("tunnels") || c.Enabled("mwan") {
		t.Errorf("%+v", c)
	}
	c, _, err = load(nil, "-apikey=k", "-accountid=a", "-debug=true", "-devices=false", "-users=true", "-tunnels=true", "-dex=true", "-interface=0.0.0.0", "-port=9184")
	if err != nil || c.Enabled("devices") || c.APIKey != "k" {
		t.Errorf("%+v, %v", c, err)
	}
}

func TestPersonalDataIsOptIn(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		args []string
		want bool
	}{
		{want: false},
		{env: map[string]string{"DEVICES": "", "USERS": ""}, want: false},
		{env: map[string]string{"DEVICES": "false", "USERS": "false"}, want: false},
		{env: map[string]string{"DEVICE_HEALTH": "true"}, want: false},
		{env: map[string]string{"PERSONAL_DATA": "true"}, want: true},
		{args: []string{"-personal-data"}, want: true},
		// v1 settings that exported names and emails still do.
		{env: map[string]string{"DEVICES": "true"}, want: true},
		{env: map[string]string{"USERS": "true"}, want: true},
		{args: []string{"-users"}, want: true},
		{env: map[string]string{"DEVICES": "true"}, args: []string{"-devices=false"}, want: false},
		// The demo has no real people in it.
		{env: map[string]string{"DEMO": "true"}, want: true},
		// PERSONAL_DATA always wins.
		{env: map[string]string{"PERSONAL_DATA": "false", "DEVICES": "true", "DEMO": "true"}, want: false},
		{env: map[string]string{"USERS": "true"}, args: []string{"-personal-data=false"}, want: false},
	} {
		env := map[string]string{"API_KEY": "k"}
		for k, v := range tc.env {
			env[k] = v
		}
		c, _, err := load(env, tc.args...)
		if err != nil || c.PersonalData != tc.want {
			t.Errorf("%v %v: personal data = %v, want %v (%v)", tc.env, tc.args, c.PersonalData, tc.want, err)
		}
	}
}

func TestMistakesAreAllReported(t *testing.T) {
	_, _, err := load(map[string]string{"DEX": "yes please", "PORT": "x", "INTERVAL": "60"})
	for _, want := range []string{"DEX", "PORT", "INTERVAL", "API_KEY"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

func TestKeyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(p, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, _, err := load(map[string]string{"API_KEY_FILE": p}); err != nil || c.APIKey != "from-file" {
		t.Errorf("%+v, %v", c, err)
	}
}

func TestHelpDoesNotPrintTheToken(t *testing.T) {
	if _, out, _ := load(map[string]string{"API_KEY": "hunter2"}, "-help"); strings.Contains(out, "hunter2") {
		t.Error("help text contains the token")
	}
}

func TestSeveralAccounts(t *testing.T) {
	c, _, err := load(map[string]string{"API_KEY": "k", "ACCOUNT_ID": " a, b,,a "})
	if err != nil || strings.Join(c.AccountIDs, "|") != "a|b" {
		t.Errorf("%q, %v", c.AccountIDs, err)
	}
}
