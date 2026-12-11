package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDeviceRegistryLoadsOnRestartAndCannotOverrideMaster(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "master.key"), []byte(strings.Repeat("m", 40)), 0600)
	body := `server:
  address: 127.0.0.1
  allow_insecure_loopback: true
admin:
  enabled: true
  public_origin: https://admin.example
security:
  device_keys_file: state/devices.yaml
  keys:
    master:
      tenant_id: a
      secret_file: master.key
      roles: [service]
      scopes: ["server:status"]
tenants:
  a:
    issuer: issuer-a
`
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte(body), 0600)
	c, e := Load(path)
	if e != nil {
		t.Fatal(e)
	}
	records := map[string]Device{"device-1": {TenantID: "a", EquipmentID: "42", Subject: "device-1", Secret: strings.Repeat("d", 43)}}
	scopes := append(DeviceScopes(), "topics:subscribe")
	if err := ValidateDeviceScopes(scopes); err != nil {
		t.Fatal("topic subscription must be grantable", err)
	}
	device := records["device-1"]
	device.Scopes = &scopes
	records["device-1"] = device
	if e = WriteDevices(c.Security.DeviceKeysFile, records); e != nil {
		t.Fatal(e)
	}
	loaded, e := Load(path)
	if e != nil {
		t.Fatal(e)
	}
	if loaded.Security.Keys["device-1"].EquipmentID != "42" || loaded.Security.Keys["device-1"].Secret != records["device-1"].Secret || !slices.Equal(loaded.Security.Keys["device-1"].Roles, []string{"reader", "service"}) {
		t.Fatal("registry auth key not restored")
	}
	if strings.Contains(strings.Join(loaded.Security.Keys["device-1"].Scopes, ","), "api:") {
		t.Fatal("device unexpectedly privileged")
	}
	if !slices.Contains(loaded.Security.Keys["device-1"].Scopes, "topics:subscribe") {
		t.Fatal("topic subscription grant lost on restart")
	}
	if slices.Contains(DeviceScopes(), "topics:subscribe") {
		t.Fatal("topic subscription must remain opt-in")
	}
	saved, _ := os.ReadFile(path)
	if string(saved) != body {
		t.Fatal("master config changed")
	}
	records["master"] = records["device-1"]
	delete(records, "device-1")
	WriteDevices(c.Security.DeviceKeysFile, records)
	if _, e = Load(path); e == nil {
		t.Fatal("registry overrode master key")
	}
}
func TestAdminConfigurationFailClosed(t *testing.T) {
	for _, origin := range []string{"http://public.example", "https://admin.example/", "https://user:password@admin.example", "https://admin.example?x=1", "*", ""} {
		c := &Config{Admin: Admin{Enabled: true, PublicOrigin: origin}, Security: Security{DeviceKeysFile: filepath.Join(t.TempDir(), "devices.yaml")}, Server: Server{Address: "127.0.0.1", AllowInsecureLoopback: true}}
		if e := c.prepareAdmin(""); e == nil {
			t.Errorf("accepted origin %q", origin)
		}
	}
	c := &Config{Admin: Admin{Enabled: true, PublicOrigin: "http://localhost:8090"}, Security: Security{DeviceKeysFile: filepath.Join(t.TempDir(), "devices.yaml")}, Server: Server{Address: "127.0.0.1", AllowInsecureLoopback: true}}
	if e := c.prepareAdmin(""); e != nil {
		t.Fatal("loopback development", e)
	}
	c.Server.Address = "0.0.0.0"
	c.Server.AllowInsecureHTTP = true
	if e := c.prepareAdmin(""); e == nil {
		t.Fatal("public HTTP admin accepted")
	}
}
func TestDeviceRegistryRejectsInvalidAndNeverLeaksSecretInErrors(t *testing.T) {
	secret := strings.Repeat("private", 10)
	c := &Config{Tenants: map[string]Tenant{"a": {}}, Security: Security{Keys: map[string]Key{}}}
	for _, record := range []Device{{TenantID: "other", EquipmentID: "42", Subject: "device", Secret: secret}, {TenantID: "a", EquipmentID: "../42", Subject: "device", Secret: secret}, {TenantID: "a", EquipmentID: "42", Subject: "device", Secret: "short"}} {
		_, e := c.WithDevices(map[string]Device{"device": record})
		if e == nil || strings.Contains(e.Error(), secret) {
			t.Fatal("invalid record accepted or secret leaked")
		}
	}
	path := filepath.Join(t.TempDir(), "devices.yaml")
	os.WriteFile(path, []byte("devices: {}\nunknown: "+secret), 0600)
	if _, e := ReadDevices(path); e == nil || strings.Contains(e.Error(), secret) {
		t.Fatal("bad registry accepted or disclosed")
	}
}

func TestAdminMultipleOriginsConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, legacy string
		origins      []string
		valid        bool
	}{
		{"list only", "", []string{"https://admin.example", "https://alias.example"}, true},
		{"legacy and alias", "https://admin.example", []string{"https://alias.example"}, true},
		{"invalid alias", "https://admin.example", []string{"https://alias.example/"}, false},
		{"empty alias", "https://admin.example", []string{""}, false},
		{"public HTTP alias", "https://admin.example", []string{"http://alias.example"}, false},
		{"wildcard alias", "https://admin.example", []string{"*"}, false},
		{"invalid legacy with valid alias", "*", []string{"https://alias.example"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{Admin: Admin{Enabled: true, PublicOrigin: tc.legacy, PublicOrigins: tc.origins}, Security: Security{DeviceKeysFile: filepath.Join(t.TempDir(), "devices.yaml")}, Server: Server{Address: "127.0.0.1", AllowInsecureLoopback: true}}
			if err := c.prepareAdmin(""); (err == nil) != tc.valid {
				t.Fatalf("valid=%v, err=%v", tc.valid, err)
			}
		})
	}
}

func TestExplicitClientBindingsUniqueIncludingStaticAndInactiveKeys(t *testing.T) {
	c := &Config{Tenants: map[string]Tenant{"a": {}, "b": {}}, Security: Security{Keys: map[string]Key{"static": {TenantID: "a", ClientID: "adi", Disabled: true}}}}
	d := Device{TenantID: "a", EquipmentID: "30", ReaderID: "ecard", ClientID: "adi", Subject: "device", Secret: strings.Repeat("d", 40)}
	if _, err := c.WithDevices(map[string]Device{"device": d}); err == nil {
		t.Fatal("duplicate static client accepted")
	}
	d.TenantID = "b"
	if _, err := c.WithDevices(map[string]Device{"device": d}); err != nil {
		t.Fatal(err)
	}
	d.TenantID = "a"
	d.ClientID = ""
	other := d
	other.EquipmentID = "31"
	other.Subject = "other"
	if _, err := c.WithDevices(map[string]Device{"device": d, "other": other}); err != nil {
		t.Fatal("legacy unbound keys should load", err)
	}
	c.Security.Keys["other-static"] = Key{TenantID: "a", ClientID: "adi"}
	if _, err := c.WithDevices(nil); err == nil {
		t.Fatal("duplicate static keys accepted")
	}
}

func TestDuplicateStampExceptionIsOnlySIUIAndDistinctEquipment(t *testing.T) {
	for _, kind := range []string{"siui-bridge", "reader", "ecard", "barcodeprinter", "siui-bridge-history", "esignature-server", ""} {
		t.Run(kind, func(t *testing.T) {
			keys := map[string]Key{"a": {TenantID: "tenant", ReaderID: kind, ClientID: "stamp", EquipmentID: "1"}, "b": {TenantID: "tenant", ReaderID: kind, ClientID: "stamp", EquipmentID: "2"}}
			err := validateClientKeys(keys)
			if (err == nil) != (kind == "siui-bridge") {
				t.Fatalf("unexpected result: %v", err)
			}
			k := keys["b"]
			k.EquipmentID = "1"
			keys["b"] = k
			if validateClientKeys(keys) == nil {
				t.Fatal("same pair accepted")
			}
		})
	}
}
