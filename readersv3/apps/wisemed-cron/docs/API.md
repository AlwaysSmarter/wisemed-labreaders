# WiseMED Cron

Utilitar readersv3 pentru coadă persistentă SQLite, execuție paralelă HTTP/PHP,
cascade DAG, notificări și control local/WSM. Protocol `wisemed-cron`, port implicit
`127.0.0.1:19117`. Nu pornește module sau interogări de laborator.

## Pornire

Din `readersv3`:

```sh
bash scripts/prepare-reader-output.sh wisemed-cron
cd output/wisemed-cron
./wisemed-cron -showlog
# sau -headless / -installservice, conform runnerului comun
```

Dashboard: `/cron/`; login/configurare: `/settings/reader`; WSM: `/settings/wss`.
Configurația activă este `deployments/config.yaml`, creată din template la prima
pornire. Valorile operatorului se păstrează la actualizări. App-updates este activ,
canal stable, app_id wisemed-cron; verificare și instalare prin setările comune.

Configurați `modules.wisemed-cron` și reporniți serviciul:

```yaml
path: ./cron.db
workers: 4
tokens:
  cabinet-a: "GENERATE-A-UNIQUE-RANDOM-TOKEN-AT-LEAST-32-CHARACTERS"
allowed_origins:
  - https://backend.example.org
scripts:
  raport: /opt/wisemed/scripts/raport.php
php: /usr/bin/php
channels:
  email: {url: https://backend.example.org/cron/email, token: "provider-secret"}
  sms: {url: https://backend.example.org/cron/sms, token: "provider-secret"}
  notification: {url: https://backend.example.org/cron/notification, token: "provider-secret"}
```

Generați tokenuri cu `openssl rand -hex 32`; nu utilizați valoarea demonstrativă.
Fiecare token identifică un client. Cererile HTTP folosesc `Authorization: Bearer`.
Loginul WiseMED poate administra toate joburile numai pentru administrator local;
clienții token și WSM văd/modifică doar propriile joburi. WSM nu primește acces
administrativ global din `api:admin`. Owner/client/IP sunt stabilite de server,
nu din JSON sau headere de proxy. IP WSM vine din principalul atestat.

HTTP poate apela numai originile exacte permise, fără redirect. Restricția este
pe origine, nu pe IP rezolvat; folosiți domenii controlate. PHP rulează doar aliasuri
configurate, cu argumente separate, fără shell. Scripturile sunt cod de încredere
al operatorului, sub contul serviciului. Parametrii/rezultatele sunt stocate în
SQLite; protejați baza de date și backupurile corespunzător datelor prelucrate.

## Job, programare și cascadă

```json
{
  "name": "Raport client",
  "idempotency_key": "raport-2026-12-09-cabinet-a",
  "schedule": {"mode":"batch", "minutes":5},
  "parallelism":2,
  "input":{"client_id":123},
  "notify": {
    "success":true, "error":true,
    "mode":"morning", "morning":"08:30", "timezone":"Europe/Bucharest",
    "channels":{"email":"operator@example.org", "sms":"+40..."}
  },
  "steps":[
    {"id":"load", "kind":"http", "method":"GET",
     "target":"https://backend.example.org/report?client={{input.client_id}}"},
    {"id":"check", "kind":"http", "target":"https://backend.example.org/health"},
    {"id":"save", "kind":"php", "target":"raport",
     "depends_on":["load","check"], "args":["{{input.client_id}}","{{steps.load.json.id}}"]}
  ]
}
```

- `schedule.mode`: `immediate` (implicit), `batch` (următorul prag UTC multiplu de
  X minute; 1..10080), `at` cu `at` RFC3339 și fus explicit. Sunt execuții unice;
  nu există încă expresii crontab sau recurență automată.
- `parallelism:1` serializează jobul; valori mai mari permit ramuri simultane.
  Limita globală este `workers` (1..64). Maximum 100 pași/job.
- `depends_on` formează DAG; ciclurile și dependențele absente sunt respinse.
  Succesorii pornesc numai după succesul tuturor dependențelor. Eșecul blochează
  descendenții, dar ramurile independente continuă.
- Template-uri: `{{input.key}}`, `{{steps.ID.response}}`, `{{steps.ID.json.key}}`.
  Rezultatele trebuie să aparțină unei dependențe directe. Căile JSON traversează
  obiecte; nu implementează JSONPath sau indecși de array. Valorile din URL se
  escapează automat. Body/headers/args folosesc substituție textuală; pentru body
  JSON, furnizați JSON valid și gestionați explicit escaparea stringurilor.
- HTTP 2xx / PHP exit 0 înseamnă succes. Timeout implicit 60s, maximum 3600s.
  Răspuns/stdout: maximum 256 KiB/pas; stderr PHP este separat (tot 256 KiB),
  cu `truncated` explicit. Cascadele citesc stdout, fără avertismentele stderr.
- Joburile nu se reexecută automat după eșec. Cheia de idempotency este unică per
  owner și returnează jobul inițial, inclusiv dacă payloadul următor diferă.

## Persistență, anulare, restart

Stările și auditul sunt salvate înainte de lansarea fiecărui pas. O singură
instanță deține baza SQLite (blocare exclusivă). La restart, pașii găsiți în curs
primesc `unknown`, iar succesorii sunt blocați: operatorul verifică efectul extern
înainte să creeze alt job. Nu se promite exactly-once pentru servicii externe.
Anularea oprește pașii în așteptare și cere oprirea celor activi; nu poate retrage
efecte deja produse la destinație. Pentru PHP, CommandContext oprește procesul
pornit; scripturile nu trebuie să lase procese descendente independente.
Amânarea este permisă doar înaintea primei execuții.

Datele sunt salvate ca snapshot tranzacțional SQLite. Soluția este destinată unei
instanțe cu volum moderat; istoricul nu se șterge automat și nu există încă retenție,
arhivare, failover distribuit sau migrare automată a joburilor între instanțe.
La o eroare de persistență se oprește programarea; verificați logul serviciului.

## Notificări

`success` și `error` se aleg la creare. `error` include error, unknown, cancelled.
Modurile sunt `immediate`, `batch` cu `minutes`, `morning` (ziua următoare finalizării,
ora și fusul explicit). Se grupează după owner, canal, destinatar și termen comun,
în maximum 100 elemente/livrare. DST folosește baza de fusuri Go.

Adaptoarele sunt endpointuri HTTP configurate de operator, nu conexiuni SMTP sau
contracte specifice unui furnizor SMS. Primesc POST JSON:

```json
{"channel":"email","recipient":"operator@example.org","jobs":[
  {"delivery_id":"uuid","job_id":"uuid","name":"Raport","client":"cabinet-a",
   "state":"success","finished":"2026-12-09T06:00:00Z"}
]}
```

Răspunsurile complete rămân în logurile jobului; notificarea conține rezultatul
execuției, nu payloadurile sensibile. HTTP 2xx confirmă acceptarea de către adaptor,
nu citirea emailului sau livrarea SMS la telefon. Outbox persistent, maximum 8
încercări cu backoff exponențial. După eșec: `failed` și eroare în dashboard.
Adaptorul trebuie să deduplice individual după `delivery_id` (gruparea poate varia
la retry/restart); headerul `Idempotency-Key` conține ID-urile livrării curente.

## API și WSM

Toate rutele sunt sub `/api/cron/`:

| Metodă | Rută | Rezultat |
|---|---|---|
| POST | jobs | creare din JSON |
| GET | jobs | rezumate; limit 1..200, implicit 100; offset; X-Total-Count |
| GET | jobs/ID | stare, pași și previzualizări de răspuns (8 KiB/pas) |
| GET | jobs/ID/steps/STEP | răspunsul complet păstrat pentru pas |
| POST | jobs/ID/cancel | corp `{}` |
| POST | jobs/ID/postpone | corp `{"at":"2026-12-10T09:00:00+02:00"}` |
| GET | stats | număr joburi per stare/client/IP/oră UTC de creare |
| GET | notifications | starea livrărilor și erorile |
| GET | audit | creare, amânare, anulare și rezultat final |

Filtre jobs/stats: `client`, `ip`, `state`, `from`, `to` (date RFC3339).
API necesită JSON pentru mutații. Dashboardul afișează pagini de 100 joburi, cu navigare înainte/înapoi. Notificările/auditul returnează istoricul
vizibil; pentru volume care depășesc limita mesajului WSM, consultați HTTP local.

WSM folosește `api.request` cu aceleași rute, prin adaptorul comun:

```json
{"method":"GET","path":"/api/cron/stats"}
```

În consola remote, Server și actualizări include controale Cron pentru creare,
coadă, statistici, detalii, anulare și amânare. Configurați înrolarea WSM comună,
identitățile și drepturile API înainte de utilizare. Nu este necesară o modificare
în serverul WSM. Datele sunt limitate la principalul autentificat.

## CLI

```sh
export WISEMED_CRON_URL=http://127.0.0.1:19117
export WISEMED_CRON_TOKEN='tokenul-clientului'
./wisemed-cron ctl                   # consolă interactivă
./wisemed-cron ctl add job.json
./wisemed-cron ctl jobs
./wisemed-cron ctl get UUID
./wisemed-cron ctl cancel UUID
./wisemed-cron ctl postpone UUID 2026-12-10T09:00:00+02:00
./wisemed-cron ctl stats
./wisemed-cron ctl notifications
./wisemed-cron ctl audit
```

## Build și validare

Buildurile și instalatoarele comune sunt disponibile prin `build/` și
`go run ./tools/releasectl build --app wisemed-cron --target linux-amd64`.
Nu aplicați instalarea serviciului pe stația de dezvoltare doar pentru test.

```sh
go test -race ./modules/wisemedcron ./modules/localhttp ./apps/runner ./tools/releasectl
go vet ./modules/wisemedcron ./apps/wisemed-cron
```

Testele folosesc HTTP local simulat, baze temporare și principal WSM prin adaptor.
Furnizorii reali email/SMS, scripturile PHP de producție și serverul WSM instalat
necesită verificare în mediul de destinație cu configurația operatorului.

## Apeluri programate către API-ul WiseMED

Trimiteți un job cu Bearer la `POST /api/cron/jobs`. Exemplu pentru o rută înregistrată în aplicația destinație

```json
{"name":"Procesare","schedule":{"mode":"immediate"},"steps":[{"id":"call","kind":"wisemed","method":"POST","target":"/exemplu/procesare","params":{"id":42},"timeout_seconds":300}]}
```

Metodele POST, PUT, PATCH și DELETE trimit obiectul params ca JSON. Ruta este relativă la API-ul HTTPS configurat pentru login. Cron generează JWT la execuție și semnează metoda, ruta, timestampul și corpul brut cu tokenul clientului. WiseMED acceptă doar rutele înregistrate pentru apeluri programate. Răspunsul de succes este HTTP 2xx cu `{"ok":true}`. Nu includeți chei sau date medicale în parametri. Pentru servere externe folosiți tipul http și allowed_origins.
