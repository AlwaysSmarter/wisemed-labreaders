package monitor

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type UpdateSettings struct {
	Enabled      bool   `yaml:"enabled"`
	AppID        string `yaml:"app_id"`
	Channel      string `yaml:"channel"`
	BaseURL      string `yaml:"base_url"`
	AutoDownload bool   `yaml:"auto_download"`
	APIKey       string `yaml:"api_key,omitempty"`
}
type Settings struct {
	Roots   []string `yaml:"search_roots"`
	Modules struct {
		Updates UpdateSettings `yaml:"app-updates"`
	} `yaml:"modules"`
}

func DefaultSettings() Settings {
	var s Settings
	s.Modules.Updates = UpdateSettings{Enabled: true, AppID: "wisemed-monitor", Channel: "stable", BaseURL: "http://127.0.0.1:19090", AutoDownload: true}
	return s
}
func SettingsPath() (string, error) {
	dir, e := os.UserConfigDir()
	return filepath.Join(dir, "WiseMED", "wisemed-monitor", "config.yaml"), e
}
func LoadSettings(path string, defaults ...[]byte) (Settings, error) {
	s := DefaultSettings()
	if len(defaults) > 0 {
		if err := yaml.Unmarshal(defaults[0], &s); err != nil {
			return s, err
		}
	}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return s, SaveSettings(path, s)
	}
	if e != nil {
		return s, e
	}
	e = yaml.Unmarshal(b, &s)
	s.Modules.Updates.AppID = "wisemed-monitor"
	return s, e
}
func SaveSettings(path string, s Settings) error {
	u, e := url.Parse(s.Modules.Updates.BaseURL)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("URL update invalid")
	}
	s.Modules.Updates.AppID = "wisemed-monitor"
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	b, e := yaml.Marshal(s)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".config-*")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, path)
}
