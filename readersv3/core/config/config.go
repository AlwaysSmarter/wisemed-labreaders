package config

import (
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	path           string                            `yaml:"-"`
	Reader         ReaderConfig                      `yaml:"reader"`
	Logging        LoggingConfig                     `yaml:"logging"`
	Results        ResultsConfig                     `yaml:"results"`
	LocalHTTP      LocalHTTPConfig                   `yaml:"local_http"`
	WiseMedWS      WiseMedWSConfig                   `yaml:"wisemed_ws"`
	Analyzer       AnalyzerConfig                    `yaml:"analyzer"`
	EnabledModules []string                          `yaml:"-"`
	Modules        map[string]map[string]interface{} `yaml:"modules"`
}

type ReaderConfig struct {
	ID           string `yaml:"id"`
	Label        string `yaml:"label"`
	AnalyzerName string `yaml:"analyzer_name"`
	AnalyzerCode string `yaml:"analyzer_code"`
	DBName       string `yaml:"db_name"`
}

type LoggingConfig struct {
	VerboseLevel int `yaml:"verbose_level"`
}

type ResultsConfig struct {
	AutoConfirmWiseMED bool `yaml:"auto_confirm_wisemed"`
}

type LocalHTTPConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Address  string `yaml:"address"`
	Language string `yaml:"language"`
	TLS      bool   `yaml:"tls"`
	CORS     string `yaml:"cors_allowed_origins"`
}

type WiseMedWSConfig struct {
	Enabled          bool   `yaml:"enabled"`
	URL              string `yaml:"url"`
	HeartbeatMS      int    `yaml:"heartbeat_ms"`
	ReconnectDelayMS int    `yaml:"reconnect_delay_ms"`
}

type AnalyzerConfig struct {
	CommType string `yaml:"comm_type"`
	Protocol string `yaml:"protocol"`
}

func Load(path string) (*Config, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(blob, &cfg); err != nil {
		return nil, err
	}
	cfg.path = path
	cfg.ApplyDefaults()
	return &cfg, nil
}

func Default() *Config {
	cfg := &Config{}
	cfg.ApplyDefaults()
	return cfg
}

func (c *Config) ApplyDefaults() {
	c.migrateSIUIDataSettings()
	if c.Modules == nil {
		c.Modules = map[string]map[string]interface{}{}
	}
	syncLocalHTTPMirror(c)
	syncLoggingMirror(c)
	syncResultsMirror(c)

	// Keep an omitted display label empty so WSM can fall back to installation/type.
	c.Reader.Label = strings.TrimSpace(c.Reader.Label)
	if c.Reader.AnalyzerName == "" {
		c.Reader.AnalyzerName = c.Reader.Label
		if c.Reader.AnalyzerName == "" {
			c.Reader.AnalyzerName = c.Reader.ID
		}
	}
	if c.Reader.AnalyzerCode == "" {
		c.Reader.AnalyzerCode = strings.ToLower(strings.ReplaceAll(c.Reader.Label, " ", "-"))
		if c.Reader.AnalyzerCode == "" {
			c.Reader.AnalyzerCode = c.Reader.ID
		}
	}
	if c.LocalHTTP.Address == "" {
		c.LocalHTTP.Address = "127.0.0.1:18080"
	}
	if c.LocalHTTP.Language == "" {
		c.LocalHTTP.Language = "ro"
	}
	if strings.TrimSpace(c.LocalHTTP.CORS) == "" {
		c.LocalHTTP.CORS = "https://ldse.wisemed.eu"
	}
	if !c.LocalHTTP.Enabled {
		c.LocalHTTP.Enabled = true
	}
	syncWiseMedWSMirror(c)
	syncLocalHTTPMirror(c)
	syncLoggingMirror(c)
	syncResultsMirror(c)
}

func (c *Config) ModuleSettings(moduleID string) map[string]interface{} {
	if c.Modules == nil {
		return map[string]interface{}{}
	}
	if item, ok := c.Modules[moduleID]; ok && item != nil {
		return item
	}
	return map[string]interface{}{}
}

func (c *Config) Path() string {
	return c.path
}

func (c *Config) Save() error {
	c.ApplyDefaults()
	blob, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if c.Analyzer.Protocol == "siui-data" {
		mode = 0o600
		if err := os.Chmod(c.path, mode); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.WriteFile(c.path, blob, mode)
}

func syncLocalHTTPMirror(c *Config) {
	if c == nil {
		return
	}
	if c.Modules == nil {
		c.Modules = map[string]map[string]interface{}{}
	}
	item, ok := c.Modules["local-http"]
	if !ok || item == nil {
		item = map[string]interface{}{}
		c.Modules["local-http"] = item
	}

	if strings.TrimSpace(c.LocalHTTP.Address) == "" {
		if value, _ := item["address"].(string); strings.TrimSpace(value) != "" {
			c.LocalHTTP.Address = strings.TrimSpace(value)
		}
	} else {
		item["address"] = c.LocalHTTP.Address
	}

	if strings.TrimSpace(c.LocalHTTP.Language) == "" {
		if value, _ := item["language"].(string); strings.TrimSpace(value) != "" {
			c.LocalHTTP.Language = strings.TrimSpace(value)
		}
	} else {
		item["language"] = c.LocalHTTP.Language
	}

	if enabled, ok := item["enabled"].(bool); !c.LocalHTTP.Enabled && ok {
		c.LocalHTTP.Enabled = enabled
	} else {
		item["enabled"] = c.LocalHTTP.Enabled
	}

	if tls, ok := item["tls"].(bool); !c.LocalHTTP.TLS && ok {
		c.LocalHTTP.TLS = tls
	} else {
		item["tls"] = c.LocalHTTP.TLS
	}

	if strings.TrimSpace(c.LocalHTTP.CORS) == "" {
		if value, _ := item["cors_allowed_origins"].(string); strings.TrimSpace(value) != "" {
			c.LocalHTTP.CORS = strings.TrimSpace(value)
		} else {
			c.LocalHTTP.CORS = "https://ldse.wisemed.eu"
		}
	}
	item["cors_allowed_origins"] = c.LocalHTTP.CORS
}

func syncLoggingMirror(c *Config) {
	if c == nil {
		return
	}
	if c.Modules == nil {
		c.Modules = map[string]map[string]interface{}{}
	}
	item, ok := c.Modules["logging"]
	if !ok || item == nil {
		item = map[string]interface{}{}
		c.Modules["logging"] = item
	}
	if c.Logging.VerboseLevel <= 0 {
		switch value := item["verbose_level"].(type) {
		case int:
			if value > 0 {
				c.Logging.VerboseLevel = value
			}
		case int64:
			if value > 0 {
				c.Logging.VerboseLevel = int(value)
			}
		case float64:
			if value > 0 {
				c.Logging.VerboseLevel = int(value)
			}
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && parsed > 0 {
				c.Logging.VerboseLevel = parsed
			}
		}
		if c.Logging.VerboseLevel <= 0 {
			c.Logging.VerboseLevel = 1
		}
	}
	if c.Logging.VerboseLevel < 1 {
		c.Logging.VerboseLevel = 1
	}
	if c.Logging.VerboseLevel > 5 {
		c.Logging.VerboseLevel = 5
	}
	item["verbose_level"] = c.Logging.VerboseLevel
}

func syncResultsMirror(c *Config) {
	if c == nil {
		return
	}
	if c.Modules == nil {
		c.Modules = map[string]map[string]interface{}{}
	}
	item, ok := c.Modules["results"]
	if !ok || item == nil {
		item = map[string]interface{}{}
		c.Modules["results"] = item
	}
	if value, ok := item["auto_confirm_wisemed"].(bool); ok {
		c.Results.AutoConfirmWiseMED = value
	}
	item["auto_confirm_wisemed"] = c.Results.AutoConfirmWiseMED
}

// syncWiseMedWSMirror preserves module settings written by the settings UI.
// The legacy top-level block only supplies values missing from the module.
func syncWiseMedWSMirror(c *Config) {
	item := c.Modules["wisemed-ws"]
	if item == nil {
		item = map[string]interface{}{}
		c.Modules["wisemed-ws"] = item
	}
	if value, ok := item["enabled"].(bool); ok {
		c.WiseMedWS.Enabled = value
	} else {
		item["enabled"] = c.WiseMedWS.Enabled
	}
	if value, ok := item["url"].(string); ok {
		c.WiseMedWS.URL = strings.TrimSpace(value)
	} else {
		item["url"] = c.WiseMedWS.URL
	}
	if value, ok := item["heartbeat_ms"]; ok {
		switch v := value.(type) {
		case int:
			c.WiseMedWS.HeartbeatMS = v
		case int64:
			c.WiseMedWS.HeartbeatMS = int(v)
		case float64:
			c.WiseMedWS.HeartbeatMS = int(v)
		case string:
			c.WiseMedWS.HeartbeatMS, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if c.WiseMedWS.HeartbeatMS <= 0 {
		c.WiseMedWS.HeartbeatMS = 15000
	}
	item["heartbeat_ms"] = c.WiseMedWS.HeartbeatMS
	// All clients retry on the same documented 30-second cadence.
	c.WiseMedWS.ReconnectDelayMS = 30000
	item["reconnect_delay_ms"] = 30000
	for key, value := range map[string]interface{}{
		"auth_mode": "device_key", "tenant_id": "", "key_id": "", "issuer": "",
		"audience": "wsm-server", "secret_file": "", "token_file": "", "token_path": "", "ca_file": "",
	} {
		if _, exists := item[key]; !exists {
			item[key] = value
		}
	}
}
