package siui

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/term"
	"io"
	"os"
	"path/filepath"
	"strings"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/modules/ws"
)

// ConfigureProfilesCLI performs an offline configuration operation and exits.
// A running service must be restarted after editing its configuration on disk.
func ConfigureProfilesCLI(path, action, key string, input *os.File, output io.Writer) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	section := cfg.ModuleSettings("siui")
	if value(section["certificate_store"]) == "" {
		section["certificate_store"] = "CurrentUser"
	}
	var profiles []certificateProfile
	b, err := json.Marshal(section["certificate_profiles"])
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &profiles); err != nil {
		return err
	}
	if thumb := value(section["certificate_thumbprint"]); thumb != "" {
		found := false
		for _, p := range profiles {
			if profileKey(p.Store, p.Thumbprint) == profileKey(value(section["certificate_store"]), thumb) {
				found = true
			}
		}
		if !found {
			profiles = append(profiles, certificateProfile{Store: value(section["certificate_store"]), Thumbprint: thumb, Username: value(section["username"]), Licence: value(section["licence"]), BaseURL: value(section["base_url"]), PEBaseURL: value(section["pe_base_url"]), DocMedBaseURL: value(section["docmed_base_url"]), EInvoiceBaseURL: value(section["einvoice_base_url"]), WSS: cloneWSS(cfg.ModuleSettings("wisemed-ws"))})
		}
	}
	for i := range profiles {
		p := &profiles[i]
		if p.Username == "" {
			p.Username = value(section["username"])
			p.Licence = value(section["licence"])
		}
		if p.WSS == nil && profileKey(p.Store, p.Thumbprint) == profileKey(value(section["certificate_store"]), value(section["certificate_thumbprint"])) {
			p.WSS = cloneWSS(cfg.ModuleSettings("wisemed-ws"))
		}
		if p.WSS != nil && value(p.WSS["client_id"]) == "" {
			p.WSS["client_id"] = cfg.Reader.AnalyzerCode
		}
	}
	if action == "list" {
		for _, p := range profiles {
			fmt.Fprintf(output, "%s\t%s\t%s\n", profileKey(p.Store, p.Thumbprint), value(p.WSS["client_id"]), p.Username)
		}
		return nil
	}
	reader := bufio.NewReader(input)
	prompt := func(label, old string, secret bool) (string, error) {
		if secret {
			fmt.Fprintf(output, "%s [gol = păstrează]: ", label)
		} else {
			fmt.Fprintf(output, "%s [%s]: ", label, old)
		}
		var line string
		var e error
		if secret && term.IsTerminal(int(input.Fd())) {
			var data []byte
			data, e = term.ReadPassword(int(input.Fd()))
			line = string(data)
			clear(data)
			fmt.Fprintln(output)
		} else {
			line, e = reader.ReadString('\n')
		}
		if e != nil {
			return "", e
		}
		line = strings.TrimSpace(line)
		if line == "" {
			return old, nil
		}
		return line, nil
	}
	if action == "menu" {
		fmt.Fprintln(output, "1. Conexiune principală WiseMED\n2. Configurare certificat digital")
		choice, e := prompt("Opțiune", "1", false)
		if e != nil {
			return e
		}
		switch choice {
		case "1":
			action = "wisemed"
		case "2":
			action = "certificate"
			for _, p := range profiles {
				fmt.Fprintf(output, "%s\t%s\n", profileKey(p.Store, p.Thumbprint), value(p.WSS["client_id"]))
			}
			key, e = prompt("ID certificat", "", false)
			if e != nil {
				return e
			}
		default:
			return errors.New("opțiune invalidă")
		}
	}
	updates := map[string]interface{}{}
	if action == "wisemed" {
		s := cfg.ModuleSettings("wisemed-api")
		for _, field := range []string{"cfg_wisemed_protocol", "cfg_wisemed_ip", "cfg_wisemed_port", "cfg_wisemed_path", "cfg_wisemed_key"} {
			v, e := prompt(field, value(s[field]), field == "cfg_wisemed_key")
			if e != nil {
				return e
			}
			updates["modules.wisemed-api."+field] = v
		}
	} else if action == "certificate" {
		index := -1
		for i, p := range profiles {
			if profileKey(p.Store, p.Thumbprint) == key {
				index = i
			}
		}
		if index < 0 {
			return errors.New("profil necunoscut; folosește -list-certificates și ID-ul complet afișat")
		}
		p := &profiles[index]
		for _, field := range []struct {
			name   string
			target *string
			secret bool
		}{{"Bibliotecă PKCS#11 (Linux)", &p.PKCS11Module, false}, {"Utilizator CNAS (CUI_CAS)", &p.Username, false}, {"Licență CNAS", &p.Licence, true}, {"URL SIUI", &p.BaseURL, false}, {"URL PE", &p.PEBaseURL, false}, {"URL DocMED", &p.DocMedBaseURL, false}, {"URL eFactura", &p.EInvoiceBaseURL, false}} {
			v, e := prompt(field.name, *field.target, field.secret)
			if e != nil {
				return e
			}
			*field.target = v
		}
		for _, u := range []string{p.BaseURL, p.PEBaseURL, p.DocMedBaseURL, p.EInvoiceBaseURL} {
			if err := validateBase(u); err != nil {
				return err
			}
		}
		if p.WSS == nil {
			p.WSS = map[string]interface{}{}
		}
		for _, field := range []string{"url", "client_id", "tenant_id", "key_id", "issuer", "audience", "subject", "auth_mode", "device_secret", "secret_file", "token_file", "token_path", "ca_file", "scopes"} {
			v, e := prompt("WSS "+field, value(p.WSS[field]), field == "device_secret")
			if e != nil {
				return e
			}
			p.WSS[field] = v
		}
		enabled, e := prompt("WSS enabled (true/false)", value(p.WSS["enabled"]), false)
		if e != nil {
			return e
		}
		if enabled != "true" && enabled != "false" {
			return errors.New("enabled must be true or false")
		}
		p.WSS["enabled"] = enabled == "true"
		if err := ws.ValidateCertificateSettings(p.WSS); err != nil {
			return err
		}
		pin, e := prompt("PIN nou", "", true)
		if e != nil {
			return e
		}
		if pin != "" {
			database := value(section["database"])
			if database == "" {
				database = "siui-jobs.db"
			}
			if !filepath.IsAbs(database) {
				database = filepath.Join(filepath.Dir(path), database)
			}
			v := pinVault{path: filepath.Join(filepath.Dir(database), "siui-token-pins.json")}
			if err := v.save(settings{Store: p.Store, Thumbprint: p.Thumbprint}, pin, false, false); err != nil {
				return err
			}
		}
		updates["modules.siui.certificate_profiles"] = profiles
		// Keep the legacy active snapshot consistent so startup cannot overwrite it.
		if profileKey(p.Store, p.Thumbprint) == profileKey(value(section["certificate_store"]), value(section["certificate_thumbprint"])) {
			for k, v := range map[string]string{"username": p.Username, "licence": p.Licence, "base_url": p.BaseURL, "pe_base_url": p.PEBaseURL, "docmed_base_url": p.DocMedBaseURL, "einvoice_base_url": p.EInvoiceBaseURL} {
				updates["modules.siui."+k] = v
			}
			fiscal, cas := splitUsername(p.Username)
			updates["modules.siui.fiscal_code"] = fiscal
			updates["modules.siui.cas_code"] = cas
		}
	} else {
		return errors.New("unknown configuration action")
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	if err := config.Update(path, updates); err != nil {
		return err
	}
	fmt.Fprintln(output, "Configurație salvată. Repornește serviciul siui-bridge pentru aplicare.")
	return nil
}
