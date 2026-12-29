package runner

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/shared/appmeta"
	"wisemed-labreaders/readersv3/shared/appupdates"
)

// One coordinator owns both scheduled and manual work for this application.
// Returning from Start drains the runtime only after an updater has launched.
type scheduledUpdates struct {
	mu       sync.Mutex
	status   map[string]interface{}
	requests chan string
	stopped  bool
	path     string
	load     func() (*config.Config, error)
	apply    func(string, *config.Config, string, string) error
	now      func() time.Time
}

func (*scheduledUpdates) ID() string { return "runner-updates" }

// UpdateCoordinator is also used by the tray monitor and update server,
// which have their own process and HTTP lifecycles.
type UpdateCoordinator interface {
	Start(context.Context) error
	UpdateStatus() map[string]interface{}
	RequestUpdate(string) error
}

func NewUpdateCoordinator(path, appID string) UpdateCoordinator {
	u := &scheduledUpdates{}
	u.initialize(path, appID)
	return u
}
func NewScheduledUpdates() module.Module { return &scheduledUpdates{} }
func (u *scheduledUpdates) initialize(path, appID string) {
	u.path = path
	u.load = func() (*config.Config, error) { return config.Load(u.path) }
	u.apply = applyDownloadedUpdate
	u.now = time.Now
	u.requests = make(chan string, 1)
	u.status = map[string]interface{}{
		"ok": true, "state": "idle", "icon": "off", "busy": false,
		"message":         "Actualizările se verifică la pornire și la fiecare 15 minute între 19:00 și 07:00. Instalarea automată are loc în intervalul nocturn (ora calculatorului).",
		"current_version": appmeta.CurrentVersion(), "app_id": appID,
		"schedule": "19:00–07:00", "interval_minutes": 15,
		"timezone": u.now().Location().String(), "next_check_at": nextUpdateCheck(u.now(), appID == "siui-bridge").Format(time.RFC3339),
		"run_mode": "standalone", "automatic_install": os.Getenv("WISEMED_CONTAINER") != "1",
	}
	if appID == "siui-bridge" {
		u.status["schedule"] = "24/7"
		u.status["message"] = "Verificare la pornire și la fiecare 15 minute. Instalare automată între 19:00 și 07:00."
	}
	if appID == "wisemed-cash-register" {
		u.status["message"] = "Actualizare automată la pornire, indiferent de oră. Verificări periodice la fiecare 15 minute între 19:00 și 07:00."
	}
	if currentRunsAsService() {
		u.status["run_mode"] = "service"
	}
	if os.Getenv("WISEMED_CONTAINER") == "1" {
		u.status["run_mode"] = "container"
	}
	if cfg, err := u.load(); err == nil {
		settings := cfg.ModuleSettings("app-updates")
		u.status["enabled"] = boolSettingDefault(settings, "enabled", true)
		u.status["auto_download"] = boolSettingDefault(settings, "auto_download", true)
	}
}
func (u *scheduledUpdates) Init(rt module.Runtime) error {
	u.initialize(rt.ConfigPath(), rt.ReaderID())
	rt.RegisterService("app-update-controller", u)
	rt.AddMenu(module.MenuEntry{ID: "update", Group: "main", Label: "Update", Path: "/update", Order: 80})
	return nil
}

func inUpdateWindow(now time.Time) bool { return now.Hour() >= 19 || now.Hour() < 7 }

// Walk real minutes so DST transitions and local time offsets remain correct.
// 07:00 is excluded; the last scheduled check is 06:45.
func nextNightUpdate(now time.Time) time.Time {
	return nextUpdateCheck(now, false)
}

func nextUpdateCheck(now time.Time, allDay bool) time.Time {
	next := now.Truncate(time.Minute).Add(time.Minute)
	for (!allDay && !inUpdateWindow(next)) || next.Minute()%15 != 0 {
		next = next.Add(time.Minute)
	}
	return next
}

func (u *scheduledUpdates) UpdateStatus() map[string]interface{} {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make(map[string]interface{}, len(u.status))
	for key, value := range u.status {
		out[key] = value
	}
	return out
}
func (u *scheduledUpdates) set(values map[string]interface{}) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for key, value := range values {
		u.status[key] = value
	}
}
func (u *scheduledUpdates) phase(state, message string) {
	icon := "off"
	if state == "error" || state == "update_available" {
		icon = "alert"
	}
	if state == "up_to_date" {
		icon = "ok"
	}
	u.set(map[string]interface{}{"state": state, "message": message, "icon": icon, "ok": true})
}
func (u *scheduledUpdates) RequestUpdate(action string) error {
	if action != "check" && action != "install" {
		return errors.New("Acțiune update necunoscută")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return errors.New("Aplicația se oprește")
	}
	if busy, _ := u.status["busy"].(bool); busy {
		return errors.New("O actualizare sau verificare este deja în curs")
	}
	u.status["busy"] = true
	u.status["state"], u.status["message"] = "checking", "Se verifică ultima versiune disponibilă…"
	u.requests <- action // capacity one; reservation is guarded by the same lock
	return nil
}
func (u *scheduledUpdates) reserveAutomatic() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if busy, _ := u.status["busy"].(bool); busy {
		return false
	}
	u.status["busy"] = true
	return true
}
func (u *scheduledUpdates) Start(ctx context.Context) error {
	defer func() { u.mu.Lock(); u.stopped = true; u.mu.Unlock() }()
	run := func(action string) bool {
		err := u.perform(ctx, action)
		if errors.Is(err, errUpdateStarted) {
			// The independent updater owns the service stop. Exiting early can
			// let WinSW/launchd restart the old binary before files are replaced.
			if currentRunsAsService() {
				<-ctx.Done()
			}
			return true
		}
		if err != nil && ctx.Err() == nil {
			u.phase("error", err.Error())
			logUpdateEvent(fmt.Sprint(u.UpdateStatus()["app_id"]), updateFailed, "%v", err)
		}
		u.set(map[string]interface{}{"busy": false})
		return false
	}
	if ctx.Err() != nil {
		return nil
	}
	if u.reserveAutomatic() {
		if run("startup") {
			return nil
		}
	}
	for {
		allDay := u.UpdateStatus()["app_id"] == "siui-bridge"
		next := nextUpdateCheck(u.now(), allDay)
		u.set(map[string]interface{}{"next_check_at": next.Format(time.RFC3339)})
		timer := time.NewTimer(next.Sub(u.now()))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case action := <-u.requests:
			timer.Stop()
			if run(action) {
				return nil
			}
		case <-timer.C:
			night := inUpdateWindow(u.now())
			if (allDay || night) && u.reserveAutomatic() {
				action := "automatic"
				if !night {
					action = "daytime"
				}
				if run(action) {
					return nil
				}
			}
		}
	}
}

func (u *scheduledUpdates) perform(ctx context.Context, action string) error {
	cfg, err := u.load()
	if err != nil {
		return fmt.Errorf("Nu se poate citi configurația update: %w", err)
	}
	normalizeLegacyConfig(cfg)
	settings := cfg.ModuleSettings("app-updates")
	appID := firstNonEmpty(strSetting(settings, "app_id"), cfg.Reader.ID)
	enabled := boolSettingDefault(settings, "enabled", true)
	autoDownload := boolSettingDefault(settings, "auto_download", true)
	u.set(map[string]interface{}{"app_id": appID, "enabled": enabled, "auto_download": autoDownload, "trigger": action, "received_bytes": int64(0), "total_bytes": int64(0), "percent": float64(0), "latest_version": "", "release_notes": ""})
	automatic := action == "automatic" || action == "startup" || action == "daytime"
	if automatic && !enabled {
		logUpdateEvent(appID, updateCheckSkipped, "Verificare update omisa: actualizarile automate sunt dezactivate; versiune curenta %s; declansator=%s.", appmeta.CurrentVersion(), action)
		u.phase("disabled", "Actualizările automate sunt dezactivate în setări.")
		return nil
	}
	logUpdateEvent(appID, updateCheckStarted, "Verific serverul de update; versiune curenta %s; declansator=%s.", appmeta.CurrentVersion(), action)
	baseURL := appupdates.ResolveBaseURL(strSetting(settings, "base_url"))
	apiKey := strSetting(cfg.ModuleSettings("wisemed-api"), "cfg_wisemed_key")
	if appID == "wisemed-monitor" {
		apiKey = strSetting(settings, "api_key")
	}
	if baseURL == "" || apiKey == "" {
		return errors.New("Configurarea update-server este incompletă: verificați URL-ul și cheia WiseMED în Setări")
	}
	u.phase("checking", "Se verifică ultima versiune disponibilă…")
	client := appupdates.NewClient(baseURL, apiKey, appID, firstNonEmpty(strSetting(settings, "channel"), "stable"))
	checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	response, err := client.CheckContext(checkCtx, appmeta.CurrentVersion(), runtime.GOOS, runtime.GOARCH)
	cancel()
	u.set(map[string]interface{}{"checked_at": u.now().Format(time.RFC3339)})
	if err != nil {
		return fmt.Errorf("Verificarea actualizărilor a eșuat: %w", err)
	}
	u.set(map[string]interface{}{"latest_version": response.LatestVersion, "release_notes": response.ReleaseNotes, "mandatory": response.Mandatory})
	switch strings.ToLower(response.Status) {
	case "up_to_date", "latest", "ok":
		logUpdateEvent(appID, updateNoNewVersion, "Versiune curenta %s; nu a fost gasita o versiune noua.", appmeta.CurrentVersion())
		u.phase("up_to_date", "Aplicația este la ultima versiune disponibilă.")
		return nil
	case "update_available":
	default:
		return fmt.Errorf("Răspuns update-server neașteptat: %s", response.Status)
	}
	if strings.TrimSpace(response.LatestVersion) == "" {
		return errors.New("Update-server nu a furnizat versiunea pachetului")
	}
	if appupdates.CompareVersions(response.LatestVersion, appmeta.CurrentVersion()) <= 0 {
		logUpdateEvent(appID, updateNoNewVersion, "Versiune curenta %s; versiune oferita %s; nu este mai noua.", appmeta.CurrentVersion(), response.LatestVersion)
		u.phase("up_to_date", "Versiunea oferită nu este mai nouă decât cea instalată.")
		return nil
	}
	u.phase("update_available", "Este disponibilă versiunea "+response.LatestVersion+".")
	logUpdateEvent(appID, updateAvailable, "Actualizare disponibila: %s -> %s.", appmeta.CurrentVersion(), response.LatestVersion)
	// Daytime polling must not download the same pending package every 15 minutes.
	if action == "check" || action == "daytime" {
		return nil
	}
	if automatic && !autoDownload {
		logUpdateEvent(appID, updateDownloadSkipped, "Auto download dezactivat pentru versiunea %s.", response.LatestVersion)
		u.phase("update_available", "Actualizare disponibilă; instalarea automată este dezactivată. Folosiți Actualizează acum.")
		return nil
	}
	if os.Getenv("WISEMED_CONTAINER") == "1" {
		u.phase("external_update", "Actualizare disponibilă. Containerul se actualizează prin mecanismul de pe gazdă.")
		return nil
	}
	expected, err := hex.DecodeString(strings.TrimSpace(response.ChecksumSHA256))
	if err != nil || len(expected) != 32 {
		return errors.New("Pachetul nu are un checksum SHA-256 valid; instalarea nu poate continua")
	}
	u.phase("downloading", "Se descarcă versiunea "+response.LatestVersion+"…")
	logUpdateEvent(appID, updateDownloadStarted, "Se descarca versiunea %s.", response.LatestVersion)
	dir := resolveConfigPath(cfg, firstNonEmpty(strSetting(settings, "download_dir"), "./updates"))
	archive, checksum, err := client.DownloadContext(ctx, response.DownloadURL, dir, func(p appupdates.DownloadProgress) {
		u.set(map[string]interface{}{"received_bytes": p.ReceivedBytes, "total_bytes": p.TotalBytes, "percent": p.Percent})
	})
	if err != nil {
		return fmt.Errorf("Descărcarea actualizării a eșuat: %w", err)
	}
	u.phase("verifying", "Se verifică integritatea pachetului…")
	if !strings.EqualFold(strings.TrimSpace(response.ChecksumSHA256), checksum) {
		return errors.New("Checksum SHA-256 diferit; pachetul nu a fost instalat")
	}
	logUpdateEvent(appID, updateDownloaded, "Versiunea %s descarcata si verificata.", response.LatestVersion)
	if !isArchiveUpdate(archive) {
		return errors.New("Pachetul descărcat nu este o arhivă ZIP de actualizare; publicați pachetul nativ pentru această platformă")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// An automatic download can finish after the maintenance window has closed.
	startupCashRegister := action == "startup" && appID == "wisemed-cash-register"
	if automatic && !startupCashRegister && !inUpdateWindow(u.now()) {
		logUpdateEvent(appID, updateInstallDeferred, "Versiunea %s: instalare amanata dupa inchiderea intervalului nocturn.", response.LatestVersion)
		u.phase("deferred", "Pachet verificat. Instalarea este amânată până la următorul interval 19:00–07:00.")
		return nil
	}
	u.phase("installing", "Se instalează versiunea "+response.LatestVersion+". Aplicația va reporni; pagina se va reconecta.")
	logUpdateEvent(appID, updateInstalling, "Se instaleaza versiunea %s.", response.LatestVersion)
	if err := u.apply(archive, cfg, appID, response.LatestVersion); err != nil {
		return fmt.Errorf("Instalarea nu a putut fi pornită: %w", err)
	}
	return errUpdateStarted
}
