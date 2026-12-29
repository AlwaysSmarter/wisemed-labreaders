> Contractul actual pentru toate operațiile și callback-urile persistente WiseMED
> (callwmapi, lt opțional, procesare XML/ZIP pe server) este în
> [API.md](docs/API.md). Acest document păstrează și note despre interfața legacy.
> Exemplele browser și reconectarea limitată sunt documentate în secțiunea wrapper din API.md.

# SIUI Bridge — GENERAL și CLINICE

Configurarea este în **Setări → CNAS**; serviciile sunt în **Debug → GENERAL / CLINICE**.
Documentația completă, parametrii tuturor operațiilor, exemplele HTTP/JWT și WSM,
profilurile certificatelor și interpretarea rezultatelor sunt în [docs/API.md](docs/API.md).
Pe **macOS 12+**, tokenurile expuse de driver prin CryptoTokenKit sunt acceptate nativ: Antet → Recitește certificatele → selectează → Adaugă token; apoi salvează datele din Setări → CNAS. PIN-ul poate fi furnizat criptat din Setări → CNAS; după eșec, rămâne introducerea manuală. Vezi secțiunea „Token USB pe macOS” din documentația API pentru testarea OCSP și limitările serviciilor fără sesiune desktop.

Referința este disponibilă și în Help; OpenAPI este la `/api/siui/openapi.json`.

## Implementarea inițială și compatibilitate

Notele următoare descriu rutele inițiale; pentru operațiile noi și noua interfață folosește documentația de mai sus.

# WiseMED SIUI Bridge - verificări CNAS și validare paraclinice 72h

Utilitar Go din readersv3, cu aceeași infrastructură ca barcodeprinter: HTTP/HTTPS,
login WiseMED, WSM, loguri zilnice, configurare, reconfigurare, serviciu/daemon,
update și installer. Include autentificare OCSP, verificare CNP (`getInsured`),
descărcare personalizare PARA (`getProviderInfo`) și validarea paraclinicelor
`SiuiValidateWS.validateReport(reportXml, "PARA", "RQ_PARA_SRV")`.

Trimite imediat cererea primită. „72h” denumește fluxul operațional solicitat, nu
un temporizator: nu așteaptă 72 de ore și nu impune local reguli calendaristice sau
excepții CNAS. WiseMED generează cererile și decide momentul trimiterii; CNAS
stabilește eligibilitatea. Nu sunt implementate raportarea lunară, eCard/PIN de
pacient, rețete sau facturi.

## Pornire și configurare

1. Instalează pe Windows driverul tokenului furnizorului. Certificatul trebuie să
   apară în magazinul `MY` al contului care rulează utilitarul și să aibă asociată
   cheia privată. Cheia rămâne pe token. Nu se exportă/salvează fișier `.cer`.
2. Prima pornire copiază `deployments/config.install.yaml` în
   `deployments/config.yaml`. Fișierul existent se păstrează. Toate căile relative
   din module se rezolvă față de `deployments/`.
3. Configurează conexiunea WiseMED prin interfața comună sau `-reconfigure`.
   Inițializarea HTTP WiseMED trebuie să atribuie `echipament_id` înainte de WSM.
4. În **Setări → CNAS - validare 72h**, un administrator completează utilizatorul
   CNAS, selectează magazinul și apasă **Reîncarcă certificatele**. Alege după
   titular, emitent, expirare și ultimele caractere din thumbprint, apoi salvează.
   Certificatele expirate/fără asociere cu o cheie privată nu pot fi selectate.
   Certificatul înregistrat poate apărea și când tokenul este scos; prezența reală
   și PIN-ul sunt verificate de driver la conectare.
5. Introdu **Seria de licență CNAS** în același formular. Este un câmp mascat,
   salvat în `modules.siui.licence` din `deployments/config.yaml`, fără fișier
   separat. API-ul returnează `licence_configured` și indiciul `licence_hint` (`ABC…XYZ`),
   niciodată valoarea completă. Licențele cu maximum 6 caractere sunt mascate integral.
   La modificări ulterioare, câmpul gol păstrează licența salvată. Poți salva
   utilizatorul și licența pe macOS/Linux înainte de alegerea tokenului pe Windows.
   Configurația conține acest secret local; salvarea setează permisiuni 0600 pe Unix.
6. Setările HTTP/HTTPS, adresa și limba sunt cele comune. Implicit:
   `https://127.0.0.1:19112`, cu certificatul HTTPS local generat de infrastructura
   comună. Pentru test HTTP setează `local_http.tls: false` și
   `modules.local-http.tls: false`; păstrează bindul pe loopback.
7. Configurează WSM în **Debug → WSS**: cheie de echipament, tenant, issuer și URL,
   apoi activează conexiunea. Vezi `../../docs/wss-control.md`.

PIN-ul tokenului este gestionat de driverul platformei. Nu există câmp PIN în WSM,
API, YAML sau baza de date. Transportul CNAS folosește WinHTTP/Schannel și
certificatul selectat, cu validarea certificatului serverului și TLS 1.2.
Nu se urmează redirecturi și nu se retransmit automat cereri de validare.
Validarea XSD folosește `System.Xml` prin Windows PowerShell existent în sistem;
scriptul este fix, XML-ul este transmis ca date pe stdin. Nu este necesar un
proiect/runtime .NET nou. Pe macOS/Linux, interfața și WSM rulează; XSD folosește
`xmllint`, iar conectarea reală cu tokenul este disponibilă pe Windows, macOS 12+ (CryptoTokenKit) și Linux amd64/arm64 (PKCS#11).

## Testare fără validare de servicii

În Setări → CNAS, secțiunea **Verificări fără raportare de servicii**:

1. **Test local fără CNAS** merge și pe Mac, fără token/licență/CNP. Verifică schema
   și interpretarea unui răspuns fictiv fix, marcat explicit TEST LOCAL. Nu testează
   conexiunea sau autentificarea OCSP și nu indică asigurarea reală a unei persoane.
2. **Testează autentificarea OCSP** (Windows/macOS cu token configurat) face numai GET
   la `/OCSP/validator` și verifică prezența sesiunii OSCP_RESPONSE. Sesiunea nu
   apare în răspuns, în loguri sau în baza de date. Nu introduce CNP sau XML.
3. **Verificare calitate de asigurat** primește CNP și data consultării. Obține
   automat o sesiune OCSP nouă, apoi apelează `SiuiInsuredWS.getInsured`. Stările
   sunt distincte: Eroare CNAS, Inexistent, Asigurat, Neasigurat, Decedat.
4. **Descarcă personalizare PARA** (administrator) primește intervalul de date,
   extrage CUI din utilizatorul `CUI_CAS-CODE`, autentifică OCSP, apelează
   `SiuiWS.getProviderInfo` și descarcă XML/ZIP-ul returnat, numai de pe aceeași
   origine HTTPS CNAS. Fișierul ajunge în descărcările browserului, inclusiv prin WSM.

Niciunul dintre aceste butoane nu apelează validateReport. Operațiile reale se
execută pe Windows/macOS; pot fi controlate din browserul Mac prin WSM. Nu se rulează
simultan cu alte operații pe token. Timeout-ul este de 25 secunde; la expirare nu
se afișează „neasigurat”, ci o eroare. Nu există retry automat. Rezultatele/CNP-urile
nu se persistă în istoricul validărilor. Personalizarea este limitată la 1 MiB,
atât arhiva cât și XML-ul decomprimat; fișierele mai mari sunt refuzate explicit.

Formularul de **validare a serviciilor** este separat, într-o secțiune închisă
implicit; deschiderea lui nu trimite date. Trimiterea cere apăsarea propriului buton.

## Comenzi și instalare

Din directorul runtime:

```powershell
.\siui-bridge.exe -config deployments\config.yaml -showlog
.\siui-bridge.exe -config deployments\config.yaml -reconfigure
.\siui-bridge.exe -config deployments\config.yaml -headless
# Terminal elevat pentru serviciu:
.\siui-bridge.exe -config deployments\config.yaml -installservice
.\siui-bridge.exe -version
```

Serviciul Windows trebuie să ruleze sub contul care poate accesa certificatul și
cheia tokenului. Implicit installerul comun folosește LocalSystem: configurează
contul în Services → Log On, sau provisionarea LocalMachine, apoi reselectează
certificatul din interfața instanței care rulează efectiv ca serviciu. Un driver
care solicită obligatoriu dialog PIN interactiv nu poate afișa acel dialog în
Session 0; pentru el folosește rularea interactivă/headless în sesiunea utilizatorului,
sau modul noninteractiv suportat oficial de driver. Nu se copiază cheia privată.

Logurile zilnice și UI de loguri sunt cele comune. Jurnalul SIUI scrie doar ID-ul
intern al jobului și starea, fără XML medical, licență sau sesiune OCSP.
`deployments/siui-jobs.db` conține istoricul și răspunsurile CNAS; trebuie protejat
ca date medicale locale. Nu se păstrează XML-ul cererii. Nu șterge baza de date
pentru a reîncerca: ea protejează împotriva trimiterilor duplicate. Rularea simultană
a două instanțe pe aceeași bază de date este refuzată.

Build din `readersv3/`:

```sh
./scripts/prepare-reader-output.sh siui-bridge
go run ./tools/releasectl build --app siui-bridge --target windows-amd64
go run ./tools/releasectl release --app siui-bridge --target windows-amd64
```

Sunt incluse wrapper-ele standard pentru build/install/service pe platformele
comune. Windows amd64 și macOS 12+ acceptă tokenul prin driverul nativ instalat.
Linux amd64/arm64 oferă și TLS/CMS cu token prin biblioteca PKCS#11 configurată local în `modules.siui.pkcs11_module`.

## API și verificare

Vezi [protocol.md](docs/protocol.md), exemplele HTTP/WSM și datele sintetice din
[validate-request.xml](docs/validate-request.xml). Interfața CNAS include și un
formular de test XML și istoricul joburilor. Conturile obișnuite pot trimite și
consulta propriile validări; configurarea și lista certificatelor cer administrator.

```sh
go test -race ./modules/siui ./modules/localhttp ./apps/runner
go vet ./modules/siui ./apps/siui-bridge
node --test modules/localhttp/ui/siui-ui.test.cjs modules/localhttp/ui/wss-ui.test.cjs modules/localhttp/ui/wss-remote.test.cjs
```

Testele CNAS folosesc un server TLS simulat și date sintetice. Un build Windows
verificat prin cross-compilare nu dovedește funcționarea driverului USB sau
acceptarea reală CNAS. Testul final se face pe Windows, cu tokenul, contul și
cererile reale autorizate ale furnizorului.

## HTTPS local: browserul afișează „Your connection is not private”

SIUI Bridge generează aceeași autoritate locală ca celelalte readere, în
`deployments/tls/wisemed-local-root-ca.pem`; certificatul serverului include
`localhost`, `127.0.0.1` și `::1`. Aceasta este autoritatea interfeței HTTPS locale,
independentă de certificatul CNAS de pe token; tokenul nu se exportă.

Pe macOS, la pornire se verifică încrederea în Keychain și se încearcă importul
în keychain-ul utilizatorului. Acceptă autorizarea cerută de macOS. Dacă sistemul
refuză schimbarea sau aplicația rulează fără sesiune interactivă, logul indică
problema. Poți deschide `deployments/tls/wisemed-local-root-ca.pem` în **Keychain
Access**, apoi la **WiseMED Local Root CA → Trust** alegi **Always Trust**.
Pentru daemon folosește keychain-ul **System**, cu autorizare de administrator.
Închide complet și redeschide browserul după schimbarea încrederii.

Pe Linux sunt suportate `update-ca-certificates` și `update-ca-trust`. Instalarea
în magazinul sistemului cere root; fără aceste drepturi, logul indică fișierul,
directorul și comanda necesare. Browserele cu magazin separat pot necesita importul
aceleiași autorități publice în setările lor. Nu se dezactivează verificarea TLS.

Pe Windows, utilitarul verifică/importă autoritatea prin API-ul nativ în
`LocalMachine\Root`. La pornire manuală fără drepturi de administrator poate folosi
`CurrentUser\Root`, valabil numai pentru contul care rulează aplicația. Pentru un
serviciu este necesară încrederea la nivelul calculatorului. Logul precizează
magazinul folosit sau eroarea de import, fără a opri interfața HTTPS.

Pentru instalările existente, dintr-un terminal **Administrator**, deschis în
folderul utilitarului (adaptează calea dacă folosești alt fișier de configurare):

```powershell
certutil -addstore -f Root ".\deployments\tls\wisemed-local-root-ca.pem"
```

Închide complet și redeschide browserul, apoi accesează
`https://localhost:19112/settings/siui`. Nu șterge folderul `tls`: regenerarea
schimbă autoritatea care trebuie instalată. Dacă avertismentul persistă, verifică
codul exact al erorii și emitentul certificatului prezentat de browser. Un browser
pe alt calculator are nevoie de încredere în propria sa instalare.

## Actualizări

SIUI Bridge folosește mecanismul comun din runner și local-http, inclusiv la rularea
ca serviciu. Implicit, actualizările și descărcarea automată sunt activate, canalul
este `stable`, `app_id` este `siui-bridge`, iar serverul implicit este
`http://127.0.0.1:19090`, ca la celelalte utilitare. Configurează adresa serverului
real în **Server și actualizări** dacă serverul nu rulează pe același calculator.
Verificarea rulează la pornire și la fiecare 15 minute, inclusiv ziua.
Instalarea automată rămâne programată între 19:00 și 07:00, ora locală.
În log, `app-updates event=108` indică începutul verificării.
Verificarea folosește cheia WiseMED `cfg_wisemed_key`, nu licența CNAS.

În panoul CNAS sunt disponibile **Server și actualizări** și **Verifică actualizări**;
aceeași verificare este disponibilă prin click pe versiunea din interfața comună.
Serverul trebuie să aibă publicat pachetul pentru `siui-bridge` și platforma curentă.
Configurațiile existente sunt păstrate la instalare/update; dacă provin din prima
versiune cu update dezactivat, activează-l din setări. Comportamentul de descărcare,
verificare checksum și aplicare la pornire/ca serviciu este cel comun tuturor readerelor.

## OCSP: Windows error 12175

12175 indică un eșec de verificare/negociere HTTPS WinHTTP, nu un răspuns de
licență greșită primit de la CNAS. Versiunea curentă afișează și flags/cauza din
callback-ul WinHTTP: certificat expirat, CA necunoscută, nume diferit, revocare sau
Schannel. Nici sesiunea OCSP, nici licența/PIN-ul nu apar în diagnostic.

Portul este explicit în formular, implicit 443. Specificațiile CNAS 3.7.34 din
20.10.2026 indică `https://siui.e-pias.ro` și `https://sipe.e-pias.ro`, fără
instrucțiunea veche de folosire a portului 444 după emitentul certificatului.
Configurațiile explicite vechi/personalizate rămân compatibile. Schimbarea portului
nu reprezintă o soluție generală pentru erori de certificat.

La verificarea TLS directă din 3 octombrie 2026 (ora României), www.siui.ro:443
prezenta certificatul *.siui.ro emis de certSIGN Web CA, valabil până la
9 aprilie 2026 08:20:01 UTC. Aceasta este o observație la acel moment, nu o valoare
fixată în cod. Verifică data Windows și certificatul endpointului folosit.
Vechiul C# folosea o politică ce accepta orice certificat de server; noul transport
păstrează implicit verificarea TLS. Un certificat expirat la server trebuie reînnoit de
operatorul endpointului; instalarea autorității HTTPS locale nu remediază acest caz.

Pentru compatibilitate cu endpointul CNAS care raportează `flags=0x00000020`,
activează în Setări → CNAS **Permite certificatul CNAS expirat / încă nevalabil**
și salvează. Opțiunea `modules.siui.allow_invalid_server_certificate_date` este
implicit `false`, se aplică imediat și se păstrează în `deployments/config.yaml`.
Este disponibilă și prin `GET/PUT /api/siui/settings` (HTTP/HTTPS și WSM).
Ignoră exclusiv perioada de valabilitate a certificatului serverului pentru
cererile CNAS (OCSP și PIAS); numele, autoritatea și utilizarea TLS rămân verificate.
Certificatul tokenului trebuie să fie în continuare valabil. Debifează excepția
și salvează după reînnoirea certificatului serverului. Nu afectează HTTPS local,
WSM sau update serverul și nu exportă certificatul tokenului.

## Factură electronică — dashboard de test

Debug → FACTURĂ ELECTRONICĂ oferă câmpurile XSD, toate cele 14 categorii, articole multiple, totaluri exacte, XML și DataMatrix ZIP, previzualizare/tipărire, semnare CMS cu token și trimitere explicită. Consultarea facturii, ID-ului pentru ANAF și notei de refuz folosește același API HTTPS/JWT și WSM. Vezi secțiunea dedicată din [API.md](docs/API.md). Exemplul fictiv este pentru test local; nu se transmite automat la CNAS. Numerotarea „formular 13” nu a fost confirmată în documentația furnizată.

PIN-ul se configurează separat în Setări → CNAS și este afișat numai ca `<hidden>`. Windows folosește DPAPI; macOS/Linux AES-256-GCM cu cheia de instalare protejată 0600. Autentificarea automată se suspendă după 3 respingeri explicite ale PIN-ului; succesul resetează contorul. Lipsa tokenului, anularea și erorile de conexiune nu o suspendă. Introducerea manuală temporară este disponibilă pentru maximum 150 secunde. Detalii și limite în docs/API.md, secțiunea „PIN criptat și autentificare prin driver”.

## SIUI Bridge History

**Setări → History** configurează sincronizarea asincronă către utilitarul separat
[siui-bridge-history](../siui-bridge-history/README.md): URL HTTPS, cheie Bridge și CA opțională.
Coada SQLite este persistentă; păstrează cererea, rezultatul și timpii originali și reia
transferul după întreruperi. Rezultatul CNAS și `callwmapi` nu așteaptă rețeaua History.
Starea livrării este separată în `call.history`; monitorizare/retry în Setări → History.
[API, exemple și limite](../siui-bridge-history/docs/API.md).

Dashboardul principal prezintă încărcarea, graficele apelurilor, OCSP, endpointurile CNAS și cozile de livrare. Operations oferă perioade prestabilite, intervale de zile/ore, taguri colorate și detalii de audit. Vezi [API.md](docs/API.md#dashboard-operațional-și-filtre-operations).

## Docker pe EC2

Build, export în `~/dockers`, setup și update cu rollback: [ghid Docker comun](../../docker/README.md).
Scriptul `update-siui-bridge.sh` este livrat și în `output/siui-bridge/`.


## Actualizare CNAS din 20 octombrie 2026

Originile implicite sunt SIUI `https://siui.e-pias.ro`, SIPE `https://sipe.e-pias.ro`, DocMED `https://docmed.e-pias.ro`, pe HTTPS/443. Configurația `docmed_base_url` se editează din Setări CNAS, se persistă per certificat și expune patru endpoint-uri de conectivitate. Cele 22 de operații SOAP DocMED sunt disponibile separat în Debug → DOCMED și `POST /api/siui/docmed/<operație>`; nu se redirecționează operațiile SIUI existente. Vezi [API DocMED](docs/DocMED.md), inclusiv testarea unui document vechi cu GetMedicalDocumentXml. API-ul SIPE include acum `clinice.getPrescriptionsSeriesNo` pentru istoricul rețetei după serie/număr.

Vezi [auditul documentației și endpoint-urilor](../../../docs/cnas-endpoints-2026-10.md) și [API](docs/API.md). Valorile explicite existente nu sunt suprascrise la încărcare; schimbă profilul din Setări CNAS pentru migrarea unei instalări vechi.


Formularele DocMED colectează variabile, nu XML. Tipurile de document, valorile enumerate CNAS și CAS-urile sunt liste derulante; câmpurile opționale, investigațiile repetabile și PDF/ZIP se completează din formular. Bridge-ul construiește XML-ul pe server și raportează separat erorile de validare a cererii și ale răspunsului. Vezi [DocMED](docs/DocMED.md).

## Certificate multiple și WSS (2026-12-10)

Selectorul de certificat și recitirea tokenurilor sunt în antet. Un certificat nou
se adaugă de pe rândul de sub selector: „Recitește certificatele” reîncarcă lista,
selectezi certificatul după proprietar și serie, apoi apeși „Adaugă token”.
Selectorul activ afișează proprietarul și seria discret dedesubt. Apoi se configurează CNAS,
PIN și WSS pentru profilul selectat. Profilurile salvate pot fi editate și fără
USB conectat. Conexiunea principală WiseMED și portul HTTP rămân ale instalației.

Fiecare profil, identificat prin magazin + thumbprint, păstrează utilizatorul și
licența CNAS, URL-urile SIUI/PE/DocMED/eFactura, excepțiile TLS, driverul PKCS#11 și
configurația WSS. PIN-ul rămâne în seiful criptat existent, separat pe certificat.
Parafa (`client_id`) este editabilă în WSS, inclusiv cu cheia deja salvată; câmpul
cheii lăsat gol o păstrează. Actualizează aceeași parafă și în cheia din consola WSM:
`edit <key-id> siui-bridge <parafa-noua>`; cheia nu se regenerează.

Bridge-ul enumeră tokenurile la aproximativ 3 secunde și menține câte un socket
WSS pentru fiecare profil prezent. `hello_ack` confirmă prezența online; scoaterea
unui token închide doar socketul său. Selecția din interfață nu schimbă certificatele
celorlalte conexiuni. Operațiile CNAS continuă să folosească coada existentă.
Datele WSS globale vechi sunt preluate doar de profilul activ existent.

Este necesară și versiunea actualizată **wsm-server**: aceasta permite parafe SIUI
distincte pe același `equipment_id`, cu chei separate. `reader_id` trebuie să fie
`siui-bridge`. Selectează destinatarul prin parafă/conexiune; o comandă singulară
adresată numai echipamentului este refuzată dacă există mai multe tokenuri online.
În consola WSM, folosește `key-id` sau parafa pentru `key`, `edit`, `delete`, `rights`
când echipamentul are mai multe profiluri. Activarea cheii folosește `key <key-id> activate`.

Configurare CLI, fără pornirea serviciului:

```sh
./siui-bridge -config deployments/config.yaml -list-certificates
./siui-bridge -config deployments/config.yaml -reconfigure-wisemed
./siui-bridge -config deployments/config.yaml -reconfigure-certificate 'CurrentUser:THUMBPRINT'
./siui-bridge -config deployments/config.yaml -reconfigure
```

Ultima comandă oferă alegerea între conexiunea principală WiseMED și un certificat.
Modificările CLI se aplică după repornirea serviciului; modificările UI sunt aplicate
în procesul curent. Listarea nu afișează PIN-uri, licențe sau chei. Configurările și
operațiile locale se pot adresa explicit prin `?certificate_profile=CurrentUser:THUMBPRINT`;
cererile WSS sunt legate de profilul socketului receptor, indiferent de query.

Verificări locale: teste Go cu race detector, teste DOM/JavaScript și test cu două
socketuri TLS care simulează scoaterea/reinserarea unui token. Acestea nu înlocuiesc
verificarea cu driverele și tokenurile USB fizice din instalarea țintă.

Aceeași parafă poate fi înregistrată pe echipamente diferite numai pentru
`siui-bridge`, cu chei separate. Selecția după parafă ia primul bridge online găsit;
nu trimite aceeași operație la toate tokenurile. Pentru administrarea cheilor cu
aceeași parafă folosește ID-ul exact al cheii.
