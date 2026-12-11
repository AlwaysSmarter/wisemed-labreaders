package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type Admin struct {
	Enabled           bool     `yaml:"enabled"`
	PublicOrigin      string   `yaml:"public_origin"`
	PublicOrigins     []string `yaml:"public_origins,omitempty"`
	SessionTTLSeconds int      `yaml:"session_ttl_seconds"`
}

// Origins includes the legacy single origin and any explicitly configured aliases.
func (a Admin) Origins() []string {
	origins := slices.Clone(a.PublicOrigins)
	if a.PublicOrigin != "" {
		origins = append(origins, a.PublicOrigin)
	}
	return origins
}

// Device records belong to the separate writable registry, never the master config.
// JSON serialization intentionally excludes the stored secret.
type Device struct {
	ClientID    string    `yaml:"client_id,omitempty" json:"client_id"`
	TenantID    string    `yaml:"tenant_id" json:"tenant_id"`
	EquipmentID string    `yaml:"equipment_id" json:"equipment_id"`
	ReaderID    string    `yaml:"reader_id,omitempty" json:"reader_id"`
	Subject     string    `yaml:"subject" json:"subject"`
	Secret      string    `yaml:"secret" json:"-"`
	Scopes      *[]string `yaml:"scopes,omitempty" json:"-"`
}

func DeviceScopes() []string {
	return []string{"route:reply", "route:event", "route:command", "devices:debug", "connections:read", "server:status"}
}

// DevicePermissionCatalog is the bounded set editable for device credentials.
type DevicePermission struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Info        string `json:"info"`
	Example     string `json:"example"`
}

func DevicePermissionCatalog() []DevicePermission {
	return []DevicePermission{
		{"route:reply", "Trimite răspunsuri la comenzile primite; necesar pentru controlul remote al aparatului.", "Permite răspunsul la o comandă primită, folosind identificatorul de corelare al acesteia. Un reader răspunde către conexiunea solicitantului.", "După device.ping, echipamentul trimite solicitantului rezultatul printr-un mesaj reply."},
		{"route:event", "Trimite evenimente către alți clienți din tenant.", "Permite publicarea evenimentelor fără o comandă prealabilă. Readerele pot trimite notificări către o conexiune explicită sau publica pe propriile topicuri results:<reader_id> și logs:<reader_id>. Serviciile respectă regulile destinației, inclusiv route:broadcast pentru topicuri.", "Readerul reader-1 publică un rezultat pe topicul results:reader-1."},
		{"route:command", "Trimite comenzi; necesar împreună cu api:invoke pentru Deschide.", "Permite trimiterea comenzilor către alți clienți din aceeași instanță WiseMED. Apelurile API cer și api:invoke; pentru un reader, comenzile de diagnostic cer și devices:debug.", "Cu route:command și devices:debug, un reader poate cere ws.reconnect unui echipament selectat."},
		{"devices:debug", "Trimite ping, reconnect și mesaje de diagnostic altor echipamente.", "Permite unui reader să trimită device.ping, ws.reconnect și debug.message către un echipament, reader sau o conexiune. Necesită și route:command. Nu acordă acces general la API.", "Cu route:command, butonul Ping client verifică răspunsul echipamentului selectat."},
		{"connections:read", "Vede lista și starea online a echipamentelor din tenant.", "Permite listarea conexiunilor și consultarea stării echipamentelor din propria instanță, prin list_connections, equipment.list sau equipment.status. Nu permite controlul lor.", "Butonul Actualizează lista clienților afișează echipamentele conectate."},
		{"server:status", "Citește starea serverului WSM.", "Permite comanda server.status: identificarea serviciului WSM, instanța curentă, numărul de conexiuni din aceasta și ora serverului. Nu acordă acces la configurarea serverului.", "O comandă server.status arată câte conexiuni sunt active în instanța ta."},
		{"api:invoke", "Deschide console remote și apelează API-ul altor echipamente din același tenant, inclusiv operații care modifică date; necesită route:command.", "Împreună cu route:command, permite api.request către API-ul unui echipament și obținerea unui tichet pentru consola remote. Include operații care pot modifica date; se aplică și regulile API-ului destinatar.", "Deschide consola unui echipament sau apelează GET /api/status prin WSM."},
		{"api:admin", "Permite și operațiile API administrative remote; necesită api:invoke și route:command. Nu acordă login în consola admin WSM.", "Permite executarea operațiilor API care cer administrator pe echipamentul destinatar, prin adaptorul WSM. Necesită api:invoke și route:command. Nu acordă autentificare în consola administrativă a serverului WSM.", "Salvează configurarea WSS a echipamentului prin PUT /api/wss/settings."},
		{"route:broadcast", "Trimite către mai mulți destinatari din tenant; necesită dreptul corespunzător de comandă sau eveniment.", "Permite rutarea către grupuri, toate conexiunile sau un tip de client din aceeași instanță. Necesită și dreptul mesajului trimis, de exemplu route:command. Nu elimină restricțiile rolului reader sau cerința api:invoke pentru apeluri API.", "Un serviciu cu route:event și route:broadcast poate trimite un eveniment tuturor clienților de tip siui-bridge."},
		{"topics:subscribe", "Permite abonarea și dezabonarea la topicuri și primirea mesajelor adresate acestora în același tenant.", "Permite abonarea și dezabonarea la topicuri din propria instanță WiseMED, pentru primirea mesajelor publicate pe acestea. Nu acordă dreptul de a publica.", "Un client se abonează la logs:reader-1 pentru a primi evenimentele de jurnal ale readerului."},
		{"wisemed:proxy", "Permite comenzile WiseMED implementate de WSM către API-ul configurat pentru tenant; necesită upstream WiseMED configurat.", "Permite comenzile WiseMED implementate de WSM către API-ul WiseMED configurat pentru instanță. Nu este un proxy către adrese arbitrare; necesită configurarea upstreamului WiseMED.", "wisemed.fetch_file_for_analyzer solicită un fișier pentru echipamentul indicat, prin WSM."},
	}
}
func (d Device) EffectiveScopes() []string {
	if d.Scopes == nil {
		return DeviceScopes()
	}
	return slices.Clone(*d.Scopes)
}
func ValidateDeviceScopes(scopes []string) error {
	if len(scopes) == 0 {
		return errors.New("select at least one permission")
	}
	allowed := map[string]bool{}
	for _, p := range DevicePermissionCatalog() {
		allowed[p.ID] = true
	}
	seen := map[string]bool{}
	for _, scope := range scopes {
		if !allowed[scope] || seen[scope] {
			return errors.New("unknown or duplicate device permission")
		}
		seen[scope] = true
	}
	if seen["api:invoke"] && !seen["route:command"] {
		return errors.New("api:invoke requires route:command")
	}
	if seen["api:admin"] && !seen["api:invoke"] {
		return errors.New("api:admin requires api:invoke")
	}
	return nil
}
func (c *Config) prepareAdmin(base string) error {
	if c.Admin.SessionTTLSeconds == 0 {
		c.Admin.SessionTTLSeconds = 900
	}
	if c.Admin.SessionTTLSeconds < 60 || c.Admin.SessionTTLSeconds > 3600 {
		return errors.New("admin session TTL must be 60..3600 seconds")
	}
	if c.Security.DeviceKeysFile != "" {
		c.Security.DeviceKeysFile = resolve(base, c.Security.DeviceKeysFile)
	}
	if c.Admin.Enabled {
		if len(c.Admin.Origins()) == 0 {
			return errors.New("admin requires public_origin or public_origins")
		}
		for _, origin := range c.Admin.Origins() {
			u, e := url.Parse(origin)
			if e != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
				return errors.New("admin public_origin/public_origins must contain exact origins")
			}
			if u.Scheme != "https" {
				host := net.ParseIP(u.Hostname())
				listener := net.ParseIP(c.Server.Address)
				if u.Scheme != "http" || listener == nil || !listener.IsLoopback() || !c.Server.AllowInsecureLoopback || (u.Hostname() != "localhost" && (host == nil || !host.IsLoopback())) {
					return errors.New("admin requires HTTPS origin (HTTP only for explicit loopback development)")
				}
			}
		}
		if c.Security.DeviceKeysFile == "" {
			return errors.New("admin requires security.device_keys_file")
		}
	}
	return c.RefreshDevices()
}

// RefreshDevices must run while the caller excludes concurrent config publication.
// Reload reads the registry again under its admission gate, avoiding a stale config
// read overwriting a just-provisioned device.
func (c *Config) RefreshDevices() error {
	registry, err := ReadRegistry(c.Security.DeviceKeysFile)
	if err != nil {
		return err
	}
	next, err := c.WithDevices(registry.Devices)
	if err != nil {
		return err
	}
	next, err = next.WithAccess(registry)
	if err != nil {
		return err
	}
	c.KeyStates = next.KeyStates
	c.Security = next.Security
	c.Devices = next.Devices
	c.Browsers = next.Browsers
	c.ManagedTenants = next.ManagedTenants
	c.Tenants = next.Tenants
	return nil
}
func ReadDevices(path string) (map[string]Device, error) {
	registry, err := ReadRegistry(path)
	return registry.Devices, err
}
func (c *Config) WithDevices(devices map[string]Device) (*Config, error) {
	next := *c
	next.Security = c.Security
	next.Security.Keys = map[string]Key{}
	next.Devices = map[string]Device{}
	for id, k := range c.Security.Keys {
		if _, generated := c.Devices[id]; !generated {
			next.Security.Keys[id] = k
		}
	}
	seen := map[string][]Device{}
	for id, d := range devices {
		if !ValidID(id) || !ValidID(d.TenantID) || !ValidID(d.EquipmentID) || !ValidID(d.Subject) || (d.ClientID != "" && !ValidID(d.ClientID)) || (d.ReaderID != "" && !ValidID(d.ReaderID)) || len(d.Secret) < 32 || strings.TrimSpace(d.Secret) != d.Secret {
			return nil, errors.New("invalid generated device identity or secret")
		}
		if _, exists := next.Security.Keys[id]; exists {
			return nil, errors.New("generated key collides with configured key")
		}
		if _, exists := c.Tenants[d.TenantID]; !exists {
			return nil, errors.New("generated key references unknown tenant")
		}
		unique := d.TenantID + "\x00" + d.EquipmentID
		for _, other := range seen[unique] {
			if !SharedSIUIEquipment(d.ReaderID, d.ClientID, other.ReaderID, other.ClientID) {
				return nil, errors.New("duplicate generated equipment")
			}
		}
		seen[unique] = append(seen[unique], d)
		if err := ValidateDeviceScopes(d.EffectiveScopes()); err != nil {
			return nil, err
		}
		if d.Scopes != nil {
			scopes := d.EffectiveScopes()
			d.Scopes = &scopes
		}
		next.Devices[id] = d
		next.Security.Keys[id] = Key{State: c.KeyStates[id], ClientID: d.ClientID, TenantID: d.TenantID, EquipmentID: d.EquipmentID, ReaderID: d.ReaderID, Subject: d.Subject, Secret: d.Secret, Roles: []string{"reader", "service"}, Scopes: d.EffectiveScopes()}
	}
	if err := validateClientKeys(next.Security.Keys); err != nil {
		return nil, err
	}
	secrets := map[string]string{}
	for _, key := range next.Security.Keys {
		if key.Secret == "" {
			continue
		}
		if tenant, exists := secrets[key.Secret]; exists && tenant != key.TenantID {
			return nil, errors.New("different tenants must not share a signing secret")
		}
		secrets[key.Secret] = key.TenantID
	}
	return &next, nil
}
func WriteDevices(path string, devices map[string]Device) error {
	registry, err := ReadRegistry(path)
	if err != nil {
		return err
	}
	for id := range registry.Devices {
		if _, exists := devices[id]; !exists {
			delete(registry.KeyStates, id)
		}
	}
	registry.Devices = devices
	return WriteRegistry(path, registry)
}
func WriteRegistry(path string, registry Registry) error {
	if path == "" {
		return errors.New("device registry is not configured")
	}
	data, e := yaml.Marshal(registry)
	if e != nil {
		return e
	}
	if len(data) > 4*1024*1024 {
		return errors.New("device registry is full")
	}

	dir := filepath.Dir(path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".devices-*")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(tmp, path); e != nil {
		return fmt.Errorf("persist device registry: %w", e)
	}
	if d, e := os.Open(dir); e == nil {
		defer d.Close()
		_ = d.Sync()
	}
	return nil
}

// Empty client bindings belong to legacy or multi-client issuer keys. Do not infer
// their identity from reader_id: that field now denotes an application type.
func validateClientKeys(keys map[string]Key) error {
	seen := map[string][]Key{}
	for _, k := range keys {
		if k.ClientID == "" {
			continue
		}
		if !ValidID(k.ClientID) {
			return errors.New("invalid key client_id")
		}
		id := k.TenantID + "\x00" + k.ClientID
		for _, other := range seen[id] {
			if !SharedSIUIClient(k.ReaderID, k.EquipmentID, other.ReaderID, other.EquipmentID) {
				return errors.New("duplicate client_id key in tenant")
			}
		}
		seen[id] = append(seen[id], k)
	}
	return nil
}

// Only SIUI doctor stamps may be shared across distinct installations.
func SharedSIUIClient(readerA, equipmentA, readerB, equipmentB string) bool {
	return readerA == "siui-bridge" && readerB == "siui-bridge" && equipmentA != "" && equipmentB != "" && equipmentA != equipmentB
}

// A SIUI installation may host independently authenticated certificate profiles.
// Each equipment/client pair remains unique; other applications retain exclusivity.
func SharedSIUIEquipment(readerA, clientA, readerB, clientB string) bool {
	return readerA == "siui-bridge" && readerB == "siui-bridge" && clientA != "" && clientB != "" && clientA != clientB
}
