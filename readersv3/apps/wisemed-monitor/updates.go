package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"wisemed-labreaders/readersv3/shared/appmeta"
	"wisemed-labreaders/readersv3/shared/appupdates"
)

func (a *application) checkUpdates() {
	a.mu.Lock()
	if a.updateBusy {
		a.mu.Unlock()
		return
	}
	s := a.settings.Modules.Updates
	if !s.Enabled {
		a.updateStatus = "Actualizările sunt dezactivate."
		a.mu.Unlock()
		return
	}
	if s.APIKey == "" {
		a.updateStatus = "Neconfigurat: adaugă cheia de acces la serverul de actualizări. Nicio cerere nu a fost trimisă."
		a.mu.Unlock()
		return
	}
	a.updateBusy = true
	a.updateStatus = "Se verifică actualizările…"
	a.mu.Unlock()
	status := ""
	defer func() { a.mu.Lock(); a.updateBusy = false; a.updateStatus = status; a.mu.Unlock() }()
	c := appupdates.NewClient(s.BaseURL, s.APIKey, "wisemed-monitor", s.Channel)
	c.Client = &http.Client{Timeout: 30 * time.Second}
	r, e := c.Check(appmeta.CurrentVersion(), runtime.GOOS, runtime.GOARCH)
	if e != nil {
		status = "Verificare eșuată: " + e.Error()
		return
	}
	if r.Status != "update_available" {
		status = fmt.Sprintf("Versiune curentă: %s. Server: %s", appmeta.CurrentVersion(), r.Status)
		return
	}
	status = "Versiune disponibilă: " + r.LatestVersion
	if !s.AutoDownload {
		return
	}
	if len(r.ChecksumSHA256) != 64 {
		status += ". Descărcare anulată: serverul nu a furnizat un checksum SHA-256 valid."
		return
	}
	c.Client.Timeout = 10 * time.Minute
	path, checksum, e := c.Download(r.DownloadURL, filepath.Join(filepath.Dir(a.configPath), "updates"))
	if e != nil {
		status += ". Descărcare eșuată: " + e.Error()
		return
	}
	if !strings.EqualFold(checksum, r.ChecksumSHA256) {
		_ = os.Remove(path)
		status += ". Fișier respins: checksum SHA-256 diferit."
		return
	}
	status += ". Descărcat și verificat: " + path + "\nÎnchide monitorul prin Exit și aplică pachetul descărcat. Setările din profilul utilizatorului se păstrează."
}
