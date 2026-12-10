# WiseMED WSS — readere și utilitare

Transportul comun, configurarea, API-ul și fereastra de control remote sunt descrise
în [documentația WSM](../../wsm-server/docs/remote-control.md).

În toate readerele și utilitarele care folosesc WSM: **Setări → WSS**. Configurați
URL WSS și autentificarea, salvați și reconectați. Serverul trebuie provisionat cu
aceleași chei/tenant/issuer și drepturi. Nu puneți cheia principală a tenantului pe
reader; folosiți cheie legată de echipament sau token obținut de la backend.

Readerul apelează întâi API-ul HTTP de înregistrare a echipamentului. După un ID
valid, se conectează la WSS. Topbarul devine verde numai după hello_ack; la întrerupere
arată secundele până la următoarea încercare (30s). Click reîncearcă imediat.

**Debug → WSM** (`/debug/wsm`) permite lista clienților, ping, mesaj, reconnect, apelarea API prin WSS și
„Deschide” pentru aceeași interfață într-o fereastră remote. Administrarea WSS locală
cere administrator. Fereastra remote folosește doar JSON WSS pentru date; nu cere
acces direct la IP-ul readerului și nu transferă HTML prin canal.

Testare:

```sh
cd readersv3
go test -race ./...
go vet ./...
node --test modules/localhttp/ui/wss-ui.test.cjs modules/localhttp/ui/wss-remote.test.cjs
cd ../wsm-server/integration
go test -race -v ./...
```

Testul de integrare durează aproximativ 31s pentru a verifica retry-ul real de 30s.
Operațiile asupra analizorului/PAD/imprimantei necesită hardware și drivere locale;
transportul nu le emulează.

Configurarea WSS se salvează în fișierul YAML activ al aplicației, sub
`modules.wisemed-ws`, nu în SQLite. URL/enabled sunt oglindite și în `wisemed_ws`
pentru compatibilitate. Fișierele de cheie/JWT/CA sunt referințe la fișiere externe.
Trace-ul Debug WSS este în memorie și se pierde la restart. Câmpurile absente din
configurații vechi nu se completează automat cu identități inventate; tenant_id,
key_id și issuer trebuie provisionate conform serverului. Din 2026-09-23 există
un singur indicator WSS cu countdown; vechiul WiseMEDWS duplicat a fost eliminat.
Recompilați readerul pentru actualizarea interfeței încorporate în executabil.


## Formular comun de configurare

Toate cele 28 de aplicații care înregistrează modulul `wisemed-ws` folosesc
aceeași interfață încorporată, inclusiv în consola remote. Adresa este
`/settings/wss`, în submeniul Setări → WSS.

- Cheie echipament: tenant, ID cheie, emitent, audiență, subiect, cheie/fișier
  cheie și permisiunile solicitate.
- Fișier JWT: calea fișierului JWT; permisiunile vin din token.
- Endpoint JWT: calea endpointului WiseMED; permisiunile vin din token.
- Activarea, adresa WSS, ID-ul clientului și CA suplimentar rămân comune.
  Schimbarea metodei ascunde câmpurile neaplicabile și păstrează valorile salvate.

Permisiunile apar individual ca checkbox-uri numerotate, în aceeași ordine ca în consola admin WSM:

1. `route:reply`
2. `route:event`
3. `route:command`
4. `devices:debug`
5. `connections:read`
6. `server:status`
7. `api:invoke`
8. `api:admin`
9. `route:broadcast`
10. `topics:subscribe`
11. `wisemed:proxy`

Selecția existentă se păstrează; afișarea tuturor opțiunilor nu le activează automat.
Cheia serverului trebuie să permită permisiunile selectate.

Fiecare permisiune are o pictogramă „i” accesibilă prin click, atingere sau tastatură. Deschide explicația dreptului, dependențele sale și un exemplu concret, fără a modifica selecția checkbox-ului.

Settings → WSS conține numai configurarea și Deconectare / Reconectare acum. Debug → WSM conține starea conexiunii, lista clienților, ping, mesaje, test API, jurnalul WSS și aceleași acțiuni de conectare. Restricțiile consolei remote rămân aplicate.

Reconectare acum afișează un loader și este blocat simultan în Settings → WSS și Debug → WSM cât timp conectarea sau reîncercările automate sunt în curs. Butoanele se reactivează după confirmarea unei conexiuni noi sau după Deconectare. Deconectarea manuală rămâne disponibilă local; restricția de deconectare din consola remote se păstrează.

## WiseMED AI

Utilitarul `wisemed-ai` folosește clientul și autorizarea comune, plus mapping clinic explicit per tenant/subiect. API JSON: `/api/wisemed-ai/v1/`. Nu acordă drepturi clinice din `api:admin` sau headere HTTP. Evenimentele start/progress/result sunt țintite exclusiv către conexiunea atestată a apelantului și nu conțin PHI; sesiunea HTTP folosește SSE. Configurarea completă este disponibilă și în cabinetul AI pentru administratorul instanței. Detalii și limite: [README WiseMED AI](../apps/wisemed-ai/README.md).

## Sincronizarea orei și înregistrare WSM supervizată

Toate aplicațiile cu modulele comune `wisemed-ws` și `local-http` au în Setări →
WSM butoanele **Sincronizează ora** și **Înregistrează în WSM (pending)**.
Necesită administratorul aplicației și acces local la interfață; aceste două
operații nu pot fi delegate prin adaptorul WSS remote.

Sincronizarea rulează pe calculatorul aplicației, nu în browser:
- Windows: pornește Windows Time, folosește ierarhia domeniului dacă PC-ul este
  membru AD, altfel `time.windows.com`, apoi solicită resincronizarea.
- Linux: chrony (`makestep`/`waitsync`) când este disponibil; altfel systemd-timesyncd.
- macOS: activează network time și execută `sntp -sS time.apple.com`.

Operația este limitată în timp și nu cere automat elevare. Fără drepturi OS sau
NTP disponibil, arată rezultatul și comenzile de rulat ca administrator. În Docker,
sincronizați hostul. După succes solicită reconectarea WSM pentru un JWT nou.
Nu modifică fusul orar și nu dezactivează verificarea temporală a tokenurilor.

Pentru înregistrare, configurați WiseMED API și inițializați echipamentul, apoi
completați URL WSS și drepturile dorite. ID client gol folosește ID-ul aplicației
din identitate. Butonul salvează URL/ID client/CA/drepturi și solicită o cheie
pending, apoi salvează automat datele primite. Secretul este write-only în UI.
Adminul WSM aprobă cu `key <equipment-id> activate` și poate revoca accesul cu
`key <equipment-id> inactivate`. Cheile vechi nu sunt regenerate automat.
Actualizați atât WSM cât și executabilele readerelor/utilitarelor; actualizarea
containerului update-server singură nu instalează aceste funcții în aplicații.

## Identități WSM comune tuturor readerelor și utilitarelor (2026-12-04)

- `reader.id` din configurația aplicației devine `reader_id` în JWT, hello și
  înregistrare: este tipul aplicației, de exemplu `siui-bridge` sau
  `wisemed-pias-ecard`. Păstrați aceeași valoare pentru instalările aceluiași tip.
- `reader.analyzer_code` din Identitate → Cod analizor devine client_id și
  identifică instalarea în tenant. Dacă lipsește, se folosește reader.id.
  Pentru o a doua instalare completați alt Cod analizor în Identitate înainte
  de Înregistrează în WSM. Vechea setare modules.wisemed-ws.client_id este ignorată. Același client_id nu poate avea două chei explicite,
  nici două conexiuni active. Regula include cheile pending/inactive.
- `equipment_id` rămâne identitatea WiseMED, unică între conexiunile active.

Exemplu pentru stația Adi:

```yaml
reader:
  id: wisemed-pias-ecard
  analyzer_code: wisemed-pias-ecard-adi
```

În consola centrală: `add 30 wisemed-pias-ecard wisemed-pias-ecard-adi`.
Pentru cheia existentă: `edit 30 wisemed-pias-ecard wisemed-pias-ecard-adi`;
secretul rămâne același. Schimbarea Codului analizorului necesită restart și trebuie reflectată în
restricția cheii, altfel JWT este refuzat. Valorile operatorului nu sunt rescrise
automat la actualizare. Dacă reader.id fusese personalizat pentru stație, reveniți
la tipul aplicației și actualizați restricția reader_id a cheii corespunzător.

Modulul comun `modules/ws` aplică aceleași identități tuturor aplicațiilor,
inclusiv rolurilor service SIUI, în toate modurile de autentificare. Pentru
`token_file` și `token_endpoint`, emitentul trebuie să includă aceleași valori
reader_id/client_id/equipment_id ca aplicația. Lista din interfața WSM afișează
separat tipul aplicației și clientul.

Rutarea către `reader`/`readers` este către grupuri de tipuri și cere
`route:broadcast`. Pentru o comandă individuală folosiți equipment_id sau
connection_id; colectați separat răspunsurile când comanda are mai mulți destinatari.
Topicurile `results:<reader_id>` și `logs:<reader_id>` sunt comune tipului;
identificați stația prin metadatele sender_client_id/equipment_id.

Actualizarea surselor necesită rebuild și distribuirea WSM și a aplicațiilor.
Configurațiile, cheile și binarele instalate nu sunt schimbate automat.

### Nume afișat în WSM

În Identitate, „Nume afișat în WSM” folosește câmpul existent `reader.label`.
Este trimis ca `display_name` la conectarea tuturor readerelor/utilitarelor.
Dacă este gol, se folosește ID-ul clientului (`reader.analyzer_code`), apoi
`reader.id`. Numele are maximum 256 bytes UTF-8. Reporniți aplicația după
modificarea identității pentru a publica noul nume. Numele nu schimbă cheia sau
identitatea instalării. WSM refuză două conexiuni cu același client în același tenant.

## WiseMED Cron

Utilitarul `wisemed-cron` expune `/api/cron/` prin `api.request`: creare joburi,
coadă/stare, anulare/amânare, răspunsuri, notificări, audit și statistici.
În consola remote, Server și actualizări include controalele Cron. Identitatea
owner este compusă din tenantul și subiectul atestate; nu acordă acces global din
`api:admin`. Detalii: [README Cron](../apps/wisemed-cron/README.md).
