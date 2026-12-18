# WiseMed Cash Register

Utilitar WiseMED pentru case Datecs cu protocolul extins România. Integrează
runner-ul comun, serviciile Windows/macOS/Linux, login, HTTP/HTTPS, WSM și updates.
Nu activează modulele de laborator. Daisy rămâne pentru o implementare ulterioară.

## Pornire

`./wisemed-cash-register -config deployments/config.yaml`

Interfață locală implicită: http://127.0.0.1:19118/cash-register/ . Configurarea
comună și login sunt la `/settings/reader`, WSM la `/settings/wss`, acțiunile
executabile la `/debug` (redirect la pagina utilitarului, secțiunea Debug).
Opțiuni standard: `-headless`, `-installservice`, `-reconfigure`, `-showlog`, `-version`.
Instalarea serviciului trebuie executată în contul care are acces la porturile COM.
Pe Linux, utilizatorul serviciului are nevoie de acces la dispozitivele seriale.

Configurează fiecare casă cu ID stabil, nume unic, tip Datecs RO, port, baud rate,
biți, paritate, stop bits, codare, timeout, operator/parolă, POS și grupa TVA.
În protocolul documentat setarea serială uzuală este 8N1; selecțiile avansate
permit configurarea explicită a echipamentului. Nu există verificare de licență
sau serial compilat. Serialul se verifică numai la recuperarea unei operații,
pentru a nu continua bonul pe o altă casă.

Testul citește modelul, firmware-ul, seria și grupele TVA. Nu programează procentele
TVA ale casei. Grupa selectată se validează față de grupele active înainte de vânzare.
Parola operatorului nu este returnată de API; la editare, gol înseamnă neschimbat.
Configurația și jurnalul local trebuie păstrate și protejate: jurnalul conține
checkpointul bonului și datele necesare reluării sale.

## WSM / API

[API și exemple WSM](docs/API.md) · [Protocol și recuperare](docs/protocol.md).
Același API este folosit de Debug și de WSM `api.request`. Operațiile fiscale sunt
asincrone: 202 + ID, urmate de GET pentru rezultat. ID-ul operației este furnizat
de client și trebuie păstrat la reîncercare. Numerele fiscale sunt citite din casă.
Trimiterile cu același proprietar și ID sunt deduplicate durabil. Un ID reutilizat
cu alt conținut este respins. Nu există reluare automată a vânzărilor după restart.

Un port este rezervat unei singure case configurate. Operațiile aceleiași case
sunt serializate; casele diferite pot lucra concomitent. Utilitarul reconectează
periodic casele deconectate, fără să reia bonurile automat. Configurația unei case
cu bon nesoluționat nu poate fi modificată sau ștearsă.

## Build / distribuție

```
go test -race ./modules/cashregister
./scripts/prepare-reader-output.sh wisemed-cash-register
make update APP=wisemed-cash-register TARGET=windows-amd64
make installer APP=wisemed-cash-register TARGET=windows-amd64
```

`output/wisemed-cash-register/` este workspace-ul local. Installerul și update-urile
includ numai template-ul `config.install.yaml` și resurse statice; configul operatorului,
baza de date și logurile nu sunt suprascrise. Actualizările sunt activate implicit,
canal stable, app_id `wisemed-cash-register`, prin mecanismul comun. Publicarea unei
versiuni pe serverul de update nu este făcută de această implementare.

## Verificare și limite

Testele folosesc un emulator de protocol: checksum, validarea payloadurilor,
calcul monetar întreg, deduplicare, concurență, recuperare după restart și anulare.
Nu constituie testare pe hardware sau certificare fiscală. Acceptarea finală cere
modelul și firmware-ul Datecs al clientului, hârtie scoasă/reintrodusă, întreruperea
legăturii și validarea feedbackului real. Implementarea folosește profilul RO extins
al proiectului vechi; nu pretinde compatibilitate cu orice firmware Datecs.
Nu se resetează memoria fiscală, nu se fiscalizează casa și nu se emit rapoarte Z.

## Daisy Compact M

Modelul Daisy Compact M RO este integrat cu protocol serial separat, în aceleași moduri Fiscal Printer și Cash Register. Se pot citi departamentele în configurare; selecția după nume preia TVA-ul citit. Catalogul, publicarea și emiterea PLU sunt expuse prin aceleași API-uri și Debug. Pentru vânzările libere, denumirea este tipărită ca text fiscal și vânzarea se face în departamentul ales. Vezi [API](docs/API.md) pentru limitările și pașii de pregătire a casei. Integrarea este testată cu emulator, nu validată pe hardware.

### Configurare inițială și blocarea bazei

La prima pornire și cu `-reconfigure`, utilitarul solicită setările API WiseMED, citește lista unităților medicale și tipurilor de echipament și înregistrează identitatea acestei instalări. Configurarea nu solicită importuri de laborator sau sincronizarea rezultatelor. Dacă înregistrarea eșuează, eroarea este afișată și configurarea trebuie finalizată înainte de pornire.

Baza fiscală permite o singură instanță. Mesajul „already in use” indică o instanță care deține blocarea; nu șterge baza sau jurnalul fiscal. Versiunea inițială avea o inițializare dublă la pornirea din consolă, cu eroarea „already in use: <nil>”; remedierea necesită un build nou prin Update Server. După actualizare, rulează `wisemed-cash-register.exe -reconfigure` pentru selectarea unității și înregistrare.
