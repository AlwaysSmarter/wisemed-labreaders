# WiseMED Monitor

Utilitar desktop local pentru Windows, macOS și Linux. Nu folosește runnerul de
laborator, loginul/API-ul WiseMED sau WSM și nu se instalează ca serviciu.

În tray, **Aplicații WiseMED** conține câte un submeniu pentru fiecare instalare:

- 🟢 proces/serviciu pornit; 🔴 oprit; 🔵 suplimentar pentru instalare ca serviciu.
- ⚪ înseamnă că starea nu poate fi verificată; comenzile sunt dezactivate și
  explicația este disponibilă în Detalii/Configurare.
- **Detalii**: nume configurat, port/adresă HTTP configurate, equipment ID,
  serviciu și căi. Se deschide o pagină locală în browser, nu un dashboard de laborator.
- **Start** este disponibil când aplicația este oprită; **Stop** și **Restart**
  când rulează. Serviciile sunt controlate prin SCM/systemd/launchd. Procesele
  individuale sunt identificate prin executabil, configurație, PID și momentul
  creării; Stop solicită terminarea, apoi forțează oprirea după timeout.
- **Configurare**: autostart, directoare suplimentare de căutare, actualizări.
- **Exit** închide doar monitorul; readerele continuă să ruleze.

Inventarul se reîmprospătează la aproximativ 5 secunde, după terminarea scanării
precedente. Este bazat pe binarele din catalogul readerelor/utilitarelor acestui
repository, configurațiile locale, serviciile înregistrate și procesele active.
Instalările personalizate oprite, care nu sunt servicii, se adaugă prin directoarele
din Configurare. Căutarea pe disc este limitată la patru niveluri; se poate indica
direct directorul aplicației. Nu sunt scanate toate discurile. Update Server și
monitorul însuși nu sunt în catalogul readerelor controlabile.

Portul afișat este cel **configurat**, nu o probă de sănătate a listenerului.
Un serviciu instalat rămâne marcat cu albastru și când este oprit. Numele aplicațiilor
nu sunt folosite pentru kill global. Pentru servicii protejate, sistemul poate cere
privilegii prin UAC/polkit/dialogul macOS. Monitorul rămâne în sesiunea utilizatorului.

## Configurație și autostart

Configurația este separată de reader și păstrată în profilul utilizatorului:

- Windows: `%AppData%\WiseMED\wisemed-monitor\config.yaml`.
- macOS: `~/Library/Application Support/WiseMED/wisemed-monitor/config.yaml`.
- Linux: `${XDG_CONFIG_HOME:-~/.config}/WiseMED/wisemed-monitor/config.yaml`.

Prima pornire folosește `deployments/config.install.yaml` distribuit cu binarul;
opțiunile existente ale utilizatorului nu sunt suprascrise. Fișierul local are
permisiuni restrictive. Configurare permite înlocuirea/ștergerea cheii de update,
fără a afișa cheia salvată. Pagina locală ascultă exclusiv pe `127.0.0.1`, pe un port
ales de sistem, și cere un token aleatoriu per sesiune; POST validează și originea.

**Pornește automat** se referă la autentificarea utilizatorului, când există tray:

- Windows: `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`.
- macOS: `~/Library/LaunchAgents/eu.wisemed.monitor.plist`, fără KeepAlive.
- Linux: fișier XDG `autostart/wisemed-monitor.desktop`.

Setarea este opțională, inițial dezactivată. Dezactivarea ei nu închide procesul curent.
Linux necesită o sesiune desktop cu StatusNotifier/AppIndicator; unele configurații
GNOME necesită extensia pentru AppIndicator. Nu este o aplicație pentru servere fără GUI.

## Compilare și Update Server

Din `readersv3`:

```sh
make build APP=wisemed-monitor TARGET=darwin-arm64 VERSION=1.0.0
make release APP=wisemed-monitor TARGET=windows-amd64 VERSION=1.0.0
make release APP=wisemed-monitor TARGET=linux-amd64 VERSION=1.0.0
make release APP=wisemed-monitor TARGET=darwin-arm64 VERSION=1.0.0
```

Sunt disponibile țintele matricei comune: Windows 386/amd64/arm64, Linux
amd64/arm64 și macOS amd64/arm64. Windows și Linux se compilează cu Go fără CGO.
macOS folosește Cocoa: worker macOS cu Xcode Command Line Tools sau osxcross pe
serverul de build. Pentru osxcross, compilatorul se găsește ca `o64-clang` / `oa64-clang`
sau prin `WISEMED_DARWIN_CC_AMD64` / `WISEMED_DARWIN_CC_ARM64`. SDK-ul Apple trebuie
pregătit pe worker; proiectul nu îl descarcă automat.

În **Update Server → Aplicații → Nouă**:

| Câmp | Valoare |
|---|---|
| App ID | `wisemed-monitor` |
| Nume afișat | `WiseMED Monitor` |
| Activ | Da |
| Descriere | Utilitar tray pentru monitorizarea aplicațiilor WiseMED |

Salvează aplicația, selecteaz-o, apoi **Make release**, canal `stable`, OS și arhitectură.
Checkout-ul folosit de server trebuie să conțină sursele noi. Maparea este descoperită
din `apps/wisemed-monitor/deployments/config.install.yaml`; nu se creează automat o
înregistrare în baza de date a unui server existent.

Artefactele sunt în `dist/updates`, `dist/installers` și `dist/releases`:

- Windows: installer NSIS `.exe` (necesită `makensis`) și binar fără consolă.
- macOS: `.pkg` cu `WiseMED Monitor.app` în `/Applications`; un worker osxcross
  fără `pkgbuild` produce `.app.zip`, care se extrage în `/Applications`.
- Linux: `.tar.gz` cu `install.sh`, `uninstall.sh`, binar și iconiță. Extrage arhiva
  și rulează `bash install.sh` ca utilizator; instalează în directorul XDG de date
  și adaugă intrarea în meniul desktop, fără serviciu systemd.
- Toate: arhivă `.zip` de update cu binarul și fișierele statice, fără date personale.

Dacă NSIS-ul local macOS eșuează la self-test, există un fallback izolat, deja
folosit de alte utilitare din proiect:
`bash apps/wisemed-monitor/build/windows/build-with-linux-nsis.sh 1.0.0 windows-amd64`.
Acesta folosește Linux NSIS în Docker, fără a înlocui instalarea NSIS a sistemului.

Actualizările utilizează clientul comun `shared/appupdates`, cu `app_id`
`wisemed-monitor`, canal `stable`, verificare și descărcare implicit activate.
Serverul existent validează semnătura cu `cfg_wisemed_key`: configurează aceeași
cheie în monitor, unde este folosită exclusiv pentru Update Server, fără login
sau apeluri către API-ul WiseMED. Până atunci nu sunt trimise cereri de update.
URL-ul distribuit de Make release se preia la prima pornire. Descărcările sunt
verificate SHA-256. Aplicarea este manuală: Exit, înlocuirea binarului/fișierelor
statice cu cele din arhivă (pe macOS în `Contents/MacOS`), apoi redeschidere.

## Verificare fără operații asupra readerelor

```sh
go test -race ./apps/wisemed-monitor/... ./tools/releasectl ./modules/appupdateserver
go run ./apps/wisemed-monitor -version
go run ./apps/wisemed-monitor -list
```

`-list` produce JSON și nu pornește tray sau servicii. `-config /cale/config.yaml`
permite un profil separat; autostartul reține această cale. Rulează o singură instanță
per profil, folosind un lock eliberat automat inclusiv la terminare neașteptată.
