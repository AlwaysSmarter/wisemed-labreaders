# API PIAS eCard

## Autentificare și transport

API local: aceeași sesiune autentificată WiseMED ca shell-ul comun. Toate rutele
`/api/ecard/` cer autentificare; modificările cer `application/json` și, când există
Origin, aceeași origine. PIN, date medicale și fișiere TDX nu se trimit în URL.
Folosiți HTTPS când serviciul este accesat în afara loopback.

WSM: acțiunea comună `api.request`, cu `method`, `path`, `body` în payload,
în cadrul routing-ului autentificat existent. Principalul și tenantul sunt
atestate de server, nu acceptate din body. Drepturi `api:invoke`; pentru
administrare `api:admin`. Joburile sunt accesibile numai proprietarului din
transportul care le-a creat; identitatea locală nu se confundă cu cea WSM.

Exemplu payload WSM (în envelope-ul comun al clientului):

```json
{"method":"POST","path":"/api/ecard/sign/batch?async=true","body":{"operation_id":"346c04d6-675a-44f8-92af-172159720364","request":{"contract":{"cif":"COD_FURNIZOR","cui":"CUI","number":"CONTRACT","date":"2026-01-01","house":"CAS-B","provider_type":"PARA"},"expected":{"cnp":"CNP_ASTEPTAT","cid":"CID_ASTEPTAT"},"encoding":"ascii"},"items":[{"id":"serviciu-1","text":"TEXTUL EXACT"}]}}
```

## Operație asincronă cu raport unic

`POST /api/ecard/operations` primește `{operation_id, request, items?}`. `request`
este obiectul folosit la `/jobs`; `items` este permis și obligatoriu numai pentru
`sign`. Corpul JSON local are maximum 32 MiB; prin WSM se aplică limita de 4 MiB.
Batch-urile mai mari folosesc încărcarea în chunk-uri și același raport final.
Serverul creează și pune în coadă atomic operația. Nu se mai apelează `/start`.

```json
{
  "operation_id": "346c04d6-675a-44f8-92af-172159720364",
  "request": {
    "operation": "read",
    "contract": {"cif":"COD_FURNIZOR","cui":"CUI","number":"CONTRACT","date":"2023-06-30","house":"CAS-B","provider_type":"PAR"},
    "fields": ["A1","B1","B2","C1","D1","D2"]
  }
}
```

Răspunsul inițial este HTTP 202 cu `id`, `state`, `status_path`, `report_path` și
`events_path`. Folosiți un UUID stabil: retrimiterea cu aceeași identitate și același
conținut întoarce același job; conținut diferit produce 409. Un ID șters nu este
reutilizat. Deconectarea clientului nu anulează și nu repetă operația.

`GET /api/ecard/jobs/{id}/report` returnează formatul compact:

```json
{
  "operation_id": "...",
  "state": "completed",
  "used_sdk": "2.0.0.4",
  "request": {"operation":"readers"},
  "response": {"ok":true,"data":["Gemalto USB Smart Card Reader 0"],"error":null},
  "events": [{"event":"sdk_loaded","time":"..."}],
  "errors": [],
  "other_sdks": []
}
```

`used_sdk` este o valoare simplă: ID-ul ultimului SDK încercat, inclusiv la eșec.
`request`, `response`, `events` și `errors` de la nivelul principal aparțin numai
acestui SDK. `other_sdks` conține, în ordinea încercării, celelalte SDK-uri efectiv
încercate, fiecare cu `sdk`, `request`, `response`, `events`, `errors`. Nu include
SDK-uri doar configurate și nu repetă ultimul SDK. `state` indică execuția; succesul
se citește din `response.ok`. Pentru o operație în curs, `response` este null.
Solicitările PIN includ temporar `pin_request`; răspunsul PIN folosește în continuare
`POST /jobs/{id}/pin`.

Pentru `readers`, cererea raportată conține numai `operation`, iar lista cititoarelor
apare o singură dată în `response.data`. Contractul, câmpurile cardului, certificatele
și encodingul nefolosite de această operație sunt omise. Evenimentele compacte
păstrează numele, timpul și detaliile relevante, fără copia răspunsului complet în
fiecare eveniment. Mesajele informative despre selecția SDK nu sunt erori.

Pentru semnare, `response.data` păstrează și elementele deja semnate la un eșec.
Cererea principală include `items`. Instantaneul complet criptat, cu detaliile
tehnice și cronologia comună, poate fi cerut explicit cu `?diagnostics=full`.
Formatul compact este implicit și pe WSM; diagnosticul extins nu este afișat implicit.
Evenimentele operației se păstrează până la ștergerea/expirarea jobului, separat de
jurnalul global. Rapoartele vechi salvate se proiectează în același format compact;
`diagnostic_warning`, când există, semnalează istoricul care nu poate fi recuperat.

Raportul WSM peste 3 MiB produce explicit 413 cu `report_parts_path`, fără
trunchiere. Folosiți `/jobs/{id}/report?part=0`, apoi toate părțile până la `parts-1`.
Fiecare răspuns include `data_base64`, `encoding:base64-json-utf8`, `part`, `parts`,
`total_bytes` și SHA-256 al întregului JSON. Concatenați octeții decodați, verificați
hash-ul și decodați o singură dată JSON-ul final. Părțile sunt disponibile numai
pentru operații terminate și prin același transport/proprietar; autentificarea
locală nu oferă acces la joburile unui proprietar WSM.

## Abonare WSM la busul de evenimente eCard

Prin `api.request`, apelați `POST /api/ecard/events/subscribe` cu
`{"hardware":true}` înainte de operație. Fără `job_id`, abonarea primește operațiile
proprietarului curent; cu `job_id`, numai acea operație. `hardware:true` include și
evenimentele fizice ale stației, fără datele operațiilor altui utilizator.
Nu se acceptă connection ID din cerere: destinația vine din identitatea atestată WSM.
Dispozitivul trebuie să aibă permisiunea WSM existentă `route:event`.

Abonarea întoarce `subscription_id` și `expires_at` (30 minute). Reînnoire:
POST cu același `subscription_id`; oprire: DELETE cu acel ID. La reconectare WSM
sau restart aplicație se creează o abonare nouă. Maximum 32 abonări/proprietar.

Evenimentele sunt trimise prin rutarea WSM către conexiunea abonată:

```json
{
  "event": "ecard.event",
  "instance_id": "...",
  "data": {"id":123,"time":"...","job":"...","source":"cnas-wrapper-1.0.0.0","event":"sdk_changed","data":{"previous_sdk":"2.0.0.4","sdk":"cnas-wrapper-1.0.0.0","reason":"previous_sdk_failed","previous_sdk_code":-29}},
  "report_path": "/api/ecard/jobs/.../report"
}
```

Sunt publicate `sdk_selected`, `sdk_changed`, etapele hostului/wrapperului,
solicitarea PIN fără valoarea PIN, citirea/semnarea și rezultatele, plus evenimentele
PC/SC de introducere/retragere card. `operation_finished` include `operation_report`
cu pachetul final complet. Dacă pachetul depășește limita live, include
`report_delivery:chunked` și `report_parts_path`. Live este best-effort; ID-urile
persistate permit recuperarea după întrerupere. Pentru replay folosiți
`GET /api/ecard/events?job_id={id}&after=0`, apoi `cursor` drept `after` până la
pagina goală. Fără `job_id` se citește jurnalul global accesibil utilizatorului.
PIN, tokenuri și chei sunt omise; flagurile `pin_attempted` și `_offline_token`
rămân booleene vizibile. Raportul și evenimentele aparțin aceleiași operații.

## Apel unic batch

`POST /api/ecard/sign/batch` primește întreg batch-ul și returnează întreg rezultatul
la terminare. JSON: `operation_id` UUID recomandat, `request` și `items` ca în
exemplul de mai sus. Operația este întotdeauna `sign`; nu este necesară în request.
`encoding`: `ascii` implicit, respinge caracterele non-ASCII în loc să le înlocuiască
silențios cu `?`; alternativ `utf-8`. Fără trim, normalizare Unicode sau newline.
`certificate`: `insured` implicit, alternativ `mai` dacă SDK/cardul îl suportă.

`operation_id` poate fi ales de client înainte de apel, inclusiv pentru polling
și PIN în paralel cu apelul sincron. Aceeași identitate + același conținut + același
ID returnează același job; alt conținut/proprietar produce 409. Un ID șters/expirat
nu este reutilizat. Fără operation_id serverul generează unul; după pierderea
conexiunii NU retrimiteți orbește un batch fără ID stabil.

Headerul `X-ECard-Job-ID` este trimis înaintea așteptării pe HTTP local. Clientul
poate interoga jobul și răspunde solicitărilor PIN în timp ce apelul original
rămâne deschis. HTTP 200 al apelului sincron înseamnă că jobul a fost admis;
rezultatul se decide din `job.state`, nu doar din codul HTTP. Răspuns:

```json
{"job":{"id":"...","state":"completed","operation":"sign","sdk":"2.0.0.4","total":2,"completed":2,"created":0},"items":[{"id":"1","ok":true,"signature":"BASE64_CMS"},{"id":"2","ok":true,"signature":"BASE64_CMS"}]}
```

`?async=true` păstrează încărcarea într-un singur call și returnează imediat 202 cu
ID/stare. Folosiți-l pentru UI, PIN de la PC prin WSM și batch-uri mari. WSM are
limite comune de 4 MiB request/response; apelul sincron WSM admite maximum 100
itemi și nu extinde limitele serverului/clientului intermediar. Pentru volume
mari folosiți paginare. Apelul local unic acceptă până la 32 MiB JSON. Batch-uri
mai mari se încarcă în chunk-uri prin API-ul de joburi de mai jos.

În caz de disconnect, jobul continuă până la final/deadline/anulare explicită.
Nu există replay automat. La o eroare, elementele deja semnate rămân accesibile;
restul nu se semnează. La restart, joburile în curs devin `interrupted`. Dacă
hostul se pierde după expedierea unei comenzi de semnare/scriere, rezultatul poate
fi `unknown`; nu se retrimite pe alt SDK.

## Identitatea pacientului

`request.expected` trebuie să conțină CNP și/sau CID. Se citește identitatea de pe
card înaintea primei semnări:

- CNP normal: dacă există CNP așteptat, trebuie să coincidă; dacă există și CID
  așteptat, trebuie să coincidă și acesta.
- CNP pe card vid sau `0000000000000`: CID așteptat este obligatoriu și trebuie
  să coincidă cu CID citit de pe card. Nu se calculează CID din CNP anonimizat.
- CNP normal diferit: respingere chiar dacă CID coincide.

Hostul păstrează generația cardului și certificatul din aceeași sesiune, verifică
schimbarea înainte/după semnare și verifică CMS-ul rezultat cu certificatul
capturat. Conținutul CMS trebuie să fie identic byte cu byte cu textul encodat.
Nu verifică online lanțul/revocarea pentru a pretinde acceptare CNAS; verifică
corespondența criptografică a rezultatului.

## Joburi și operații

| Rută | Metodă | Rol |
|---|---|---|
| `/ui` | GET | formular eCard, transportabil și prin WSM |
| `/sign/verify` | POST | verificare CMS cu text și semnatar așteptat, fără card |
| `/health` | GET | stare serviciu, disponibilitate platformă |
| `/settings` | GET / PUT | setări active / salvare admin cu aplicare imediată |
| `/jobs` | POST | creează job în `uploading` |
| `/jobs/{id}/items` | POST | adaugă chunk semnare `{offset,items}` |
| `/jobs/{id}/start` | POST | pornește jobul o singură dată |
| `/jobs/{id}` | GET | stare, progres, cerere PIN activă |
| `/jobs/{id}/pin` | POST | răspuns `{challenge,value}`, o singură utilizare |
| `/jobs/{id}/cancel` | POST | anulează, fără a șterge rezultatele confirmate |
| `/jobs/{id}/results?offset=0&limit=20` | GET | rezultate în ordine; `next_offset` |
| `/jobs/{id}` | DELETE | șterge datele unui job încheiat |
| `/tdx/filename` | POST | calculează numele TDX din identitatea sursă, fără fișier, admin |
| `/tdx/preview` | POST | inspectează TDX și destinația, admin |
| `/tdx/migrate` | POST | migrare explicită confirmată, admin |

Prefixul tuturor rutelor este `/api/ecard`. `POST /jobs` primește obiectul Request:
`operation`, `contract`, `fields`, `data`, `cid`, `expected`, `encoding`,
`certificate`, `confirm`. Operații:

- `readers`, `status`: fără contract; listează dispozitivele/starea.
- `read`: `fields` opțional, implicit A1,B1,B2,B4,C1; returnează cod→valoare.
- `certificates`: certificate publice DER Base64.
- `sign`: încărcare itemi, identitate obligatorie; același mecanism ca batch unic.
- `activate`, `change-pin`, `reset-pin`: operațiile SDK documentate, `confirm:true`.
- `write`: `confirm:true`, `cid`, `fields`, `data` obiect CardData (structura SDK).
- `enroll`: `confirm:true`, administrator; cere explicit înrolarea prin CNAS.

Schimbarea/resetarea PIN și activarea pentru CEI sunt limitate de capabilitățile
SDK/cardului; documentația le descrie pentru cardul de sănătate. Resetarea PIN
necesită și autorizarea externă CNAS. Nu există endpoint pentru exportul cheii
private; G2/G3/G4 nu sunt expuse ca operații de citire.

PIN este cerut de evenimentul SDK; pe cititor cu tastatură se introduce fizic.
Pe cititor fără tastatură: interogați jobul, preluați `pin_request.challenge` și
`prompt`, trimiteți `{challenge,value}`. PIN-ul de autentificare poate fi reutilizat
exclusiv în memorie pentru același utilizator/card până la retragere sau eroare;
vezi secțiunea „PIN pe durata prezenței cardului”.
Timeout implicit per comandă/interacțiune: 180 secunde; job: 7200 secunde.

Limite implicite: 100.000 itemi/job, 64 KiB UTF-8/item, 256 MiB texte/job, 32 joburi
păstrate, 500 itemi/chunk, 1 MiB/chunk JSON, rezultate maximum 20/pagină. Joburile
folosesc un singur worker, fără folosirea simultană a cardului. Un mutex Windows
împiedică două hosturi ale acestei aplicații să lucreze simultan.

## Fallback

Ordinea configurată este încercată la pregătirea citirii/certificatelor/semnării,
înaintea primei semnături. Erori eligibile: SDK indisponibil/incompatibil și coduri
SDK -6,-17,-33,-34,-51,-68,-69, numai dacă nu a existat interacțiune PIN.
Nici PIN greșit, nici card blocat/retras, nici timeout, eroare UM sau operație de
scriere nu declanșează replay. După solicitarea PIN sau începerea semnării nu se
schimbă biblioteca automat. Biblioteca aleasă rămâne fixă pentru întreg batch-ul.
Erorile necunoscute se opresc; nu se inventează succes sau semnături.

## Migrare TDX

Formularul are câmpuri separate pentru contractul sursă. Completați numărul,
data și tipul originale ale înrolării (tipul contractului, de exemplu `PAR`,
nu categoria `PARA`), numele exact al calculatorului și IP:port UM original.
Butonul de copiere preia explicit contractul formularului principal; modificarea
sursei invalidează verificarea precedentă. Contractul principal rămâne neschimbat.
Migrarea păstrează contractul sursă, nu înrolează terminalul pentru un contract nou.
La nepotrivire, eroarea indică numele de fișier calculat din datele introduse.
Previzualizarea afișează atât identitatea sursă, cât și destinația.

`preview` primește:

```json
{"filename":"HASH_ORIGINAL.tdx","data_base64":"TDX_CRIPTAT_BASE64","source":{"contract":{"cif":"...","cui":"...","number":"...","date":"2026-01-01","house":"...","provider_type":"..."},"host":"NUME_VECHI","um_endpoint":"IP_REZOLVAT:443"},"confirm_digest":""}
```

Se verifică numele original față de identitate și structura criptată. Răspunsul
conține metadate fără chei, numele destinației și `confirm_digest`. `migrate`
primește același body cu digestul confirmat. Noul host este calculatorul serviciului;
UM este configurația curentă rezolvată. Rezolvarea DNS ambiguă este refuzată:
configurați IP-ul concret. Conținutul criptat rămâne identic; doar numele local
al fișierului se adaptează. Contractul original rămâne neschimbat.

Scriere numai pe Windows în ProgramData/Novensys.eCard.SDK/TerminalData, fără
job activ, cu backup înainte de înlocuire. Nu există generare automată de TDX
la pornire/card inserat. Fișierul este verificat înainte de ObtineToken pentru a
împiedica auto-înrolarea SDK atunci când lipsește sau este corupt.

## Verificarea unei semnături existente

`POST /api/ecard/sign/verify` primește:

```json
{"text":"textul exact","encoding":"ascii","signature_base64":"CMS_BASE64","certificate_base64":"X509_DER_BASE64","public_key_pem":"","detached":false}
```

Este obligatoriu certificatul așteptat sau `public_key_pem` (SPKI / RSA PKCS#1).
Cu cheie publică, CMS trebuie să conțină certificatul semnatarului. Se acceptă un
singur semnatar. `encoding` este ASCII strict sau UTF-8, fără normalizarea textului.
Pentru CMS detașat utilizați `detached:true`; conținutul inclus trebuie altfel să
coincidă byte-cu-byte. Verificarea nu accesează SDK/card/CNAS și funcționează și pe
macOS/Linux. Rezultatul `valid` reflectă verificarea CMS; biblioteca verifică și
încadrarea atributului signingTime în intervalul certificatului, dacă este prezent.
Nu validează lanțul CA, revocarea sau acceptarea CNAS, marcate explicit `false`.
Datele nu se persistă. Parserul și verificatorul sunt din
[digitorus/pkcs7](https://github.com/digitorus/pkcs7/tree/e76b763bdc49).

## Interfață de configurare și debug

- **Setări → Cititor și terminal eCard**: Detectează cititoarele creează un job
  `readers`, îl pornește, citește rezultatul și șterge jobul reușit. Selectați
  cititorul din select și salvați pentru aplicare imediată. Opțiunea automată lasă alegerea SDK-ului.
  Detectarea reflectă cititoarele accesibile contului serviciului Windows.
- **Debug eCard**: operații card și înrolare, migrare TDX, verificare CMS și
  consola tuturor rutelor eCard. Crearea jobului și pornirea sunt pași separați.
  Mutațiile necesită confirmare în consolă, iar operațiile SDK păstrează validările
  `confirm`, identitate și rol de administrator. PIN-ul nu se salvează în browser.
- Formularele folosesc transportul autentificat al paginii principale inclusiv
  prin WSM. API-urile comune server/login/WSM/actualizări rămân în paginile lor.


## Conexiune UM-CEAS configurabilă

În interfața eCard → Biblioteci și terminal, completați Producție/Test sau un
host și port personalizate, apoi salvați; setările se aplică imediat.
Butoanele completează doar formularul; nu salvează automat configurația.
Configurația existentă nu este înlocuită la încărcarea interfeței.

```yaml
modules:
  ecard:
    um_host: um-ceas.e-pias.ro
    um_port: 443
```

Producție implicită: `tcp://um-ceas.e-pias.ro:443`; test: `tcp://testumceas.siui.ro:443`.
`um_host` este un nume DNS sau IP, fără schemă, port sau cale; `um_port` este
între 1 și 65535. Sunt acceptate și adrese personalizate.
Aceste câmpuri sunt disponibile prin `GET /api/ecard/settings` și
`PUT /api/ecard/settings` (administrator), împreună cu `sdk_order` și `reader_name`.
PUT salvează în config.yaml și întoarce `restart_required: false`; GET reflectă
imediat setările salvate. Salvarea este refuzată cât există joburi
active sau în coadă.

UM-CEAS folosește eCard.SDK, care primește separat hostul și portul prin
`SetAdresaUnitateManagement`, înainte de crearea sesiunii de card. Portul 443
nu înseamnă că endpointul este HTTPS. SIUI/SIPE sunt servicii web separate,
configurate în siui-bridge, nu în eCard.

Surse: [portalul CNAS](https://portal.cnas.ro/cnas/pias/specificatii) și
`docs/CNAS/Specificatie Interfatare PIAS - Anexa 102 - Specificatii_eCard_SDK2.0.0.3-v.pdf`,
secțiunea de configurare UM (exemplul testumceas.siui.ro, port 443).


## Ordine SDK și detectarea cititoarelor

Gridul de configurare oferă câte un select pe rând, Adaugă bibliotecă, Elimină
și mutare sus/jos. Fiecare SDK apare o singură dată; rămâne cel puțin un rând.
Catalogul disponibil este expus prin `GET /api/ecard/health`, `available_sdks`.

Selectul Cititor păstrează opțiunea de selecție automată și cititorul configurat.
Detectarea folosește Windows PC/SC `SCardListReadersW`, nu catalogul SDK
`GetSupportedTerminalNames`. Rezultatul conține dispozitivele conectate și
vizibile serviciului Windows pe calculatorul țintă, inclusiv când UI este
accesată prin WSM. O selecție absentă din detectare este păstrată și marcată
„nedetectat”; detectarea nu modifică automat alegerea operatorului.
Erorile PC/SC sunt raportate ca erori, nu drept listă goală.

SDK-ul selectează un model de cititor. Numele PC/SC cu sufix de instanță este
asociat celui mai lung nume de model compatibil. Dacă sunt conectate mai multe
instanțe ale acelui model, selecția explicită este refuzată pentru a evita
folosirea altui dispozitiv. Configurațiile vechi cu numele modelului SDK își
păstrează comportamentul.

Ordinea SDK, cititorul și hostul/portul UM se persistă înainte de aplicarea în
memorie. Nu necesită restart; salvarea este refuzată cu HTTP 409 cât există
joburi active sau în coadă. Fiecare job folosește o copie stabilă a setărilor.
Această aplicare imediată privește câmpurile din formularul eCard, nu setările
generale ale serviciului (de exemplu portul HTTP).

Enumerare Windows: https://learn.microsoft.com/en-us/windows/win32/api/winscard/nf-winscard-scardlistreadersw


## Rezultate în interfață și confirmarea înrolării

Formularul operației și rezultatul sunt afișate alăturat pe desktop și unul sub
altul pe ecrane înguste. Rezultatele se încarcă automat când jobul ajunge într-o
stare finală, inclusiv rezultate parțiale după erori/anulare. Batch-urile se
afișează câte 20 de rezultate, cu Arată următoarele rezultate și reîncărcare.
Nu mai este necesară descărcarea unui fișier pentru vizualizare.
Migrarea, verificarea CMS și consola Debug au de asemenea panouri cerere/rezultat.

Pentru înrolare, activare, schimbare/resetare PIN și scriere, bifați confirmarea
vizibilă înainte de Execută. Formularul verifică această alegere înainte de a
trimite cererea; API-ul continuă să ceară `confirm: true`.
În consola Debug, bifarea confirmării explicite a unei cereri `POST /jobs`
pentru aceste operații setează și `confirm: true` în JSON-ul trimis. Confirmarea
se resetează după trimitere și la schimbarea exemplului/operației.

## Memorarea formularului Debug

Câmpurile Debug (contract, identificatori card, operație, semnare/scriere,
migrare, verificare CMS și consola API) se memorează automat în browser și se
restaurează la redeschidere. Memorarea este separată pentru fiecare instalație
și utilizator autentificat; nu se sincronizează între browsere sau calculatoare.
Butonul **Șterge valorile memorate** șterge copia locală și resetează formularul.

PIN-ul, confirmările operațiilor și fișierele TDX nu sunt memorate. În consola
API se salvează numai JSON valid, fără câmpurile PIN, password, secret,
confirm, confirm_digest și challenge; corpul răspunsului PIN nu se salvează.

## CEAS offline prin Windows Firewall

În Configurare, `CEAS offline` (`ceas_offline`, implicit false) aplică imediat
regula persistentă `WiseMED-PIAS-eCard-CEAS-Offline`. Regula blochează traficul TCP
către toate IP-urile rezolvate ale hostului UM și portul configurat, pentru toate
aplicațiile și profilurile de rețea. Nu modifică DNS-ul. Necesită Windows și
privilegii de administrator. Debifarea și salvarea elimină numai această regulă;
regula veche `WMBlockCEAS`, dacă există, nu este modificată.

La salvare și la pornirea cu opțiunea activată se rezolvă din nou hostul UM.
Schimbările DNS ulterioare necesită o nouă salvare sau repornire. Regula rămâne
activă după închiderea aplicației. Erorile firewall refuză salvarea; aplicația
încearcă restaurarea configurației firewall precedente. Erorile de restaurare
sunt afișate. Salvarea este refuzată cât timp există joburi active sau în coadă.

Blocarea simulează indisponibilitatea UM; comportamentul offline depinde de SDK
și operație. Nu generează înrolări, nu schimbă contracte și nu modifică răspunsurile
SDK pentru a transforma alte erori în autentificare offline.

## Istoric apeluri și operații

`max_jobs` limitează numai operațiile neterminate: uploading, queued, running și
waiting_pin. Operațiile completed, failed, cancelled, unknown și interrupted nu
consumă limita; nu trebuie șterse pentru a efectua un apel nou. Limita rămâne
comună stației pentru a proteja cititorul și coada de lucru.

`GET /api/ecard/jobs?offset=0` listează operațiile utilizatorului curent, câte 50,
cu `items` și `next_offset`. În Debug, secțiunea Operații și rezultate permite
vizualizarea rezultatelor paginate, anularea operațiilor active și ștergerea celor
inactive, inclusiv după reîncărcarea paginii. Retenția rezultatelor rămâne cea
configurată prin `retention_hours`.

`GET /api/ecard/history?offset=0` listează ultimele apeluri ale utilizatorului,
câte 50, cu `items`, `next_offset` și `limit`. Se păstrează ultimele 1.000 de apeluri
per utilizator, criptate în baza locală, inclusiv cereri eșuate și răspunsuri de
polling. Fiecare intrare are timpul, metoda, calea, statusul HTTP, durata, cererea
și răspunsul. Istoricul însuși și HTML-ul interfeței sunt excluse. Query string-ul
nu este înregistrat. PIN-urile, tokenurile, parolele, cheile și conținutul TDX sunt
omise. Corpurile non-JSON sau peste 64 KiB sunt înlocuite cu o explicație, nu
trunchiate în mod ambiguu. Istoricul nu reexecută operațiile și nu înlocuiește
rezultatele complete disponibile la endpoint-ul de rezultate.

## Încercări SDK la citirea cardului

Pentru operația `read`, orice eroare permite încercarea următoarei biblioteci
configurate, inclusiv eroare de transport sau după interacțiunea PIN, până la
primul succes ori epuizarea listei. Fiecare bibliotecă are o sesiune nouă; PIN-ul
introdus în browser poate fi reutilizat între apeluri dacă PC/SC
confirmă continuitatea aceluiași card. Anularea și limita
totală de timp opresc operația. Semnarea și modificările păstrează regulile stricte
de evitare a repetării. `try_next_sdk` este o decizie raportată, nu un parametru
care se setează din Debug.

Fiecare încercare de deschidere/citire este păstrată criptat, inclusiv SDK-ul,
câmpurile cerute, răspunsul, codul numeric SDK și decizia de continuare.
`GET /jobs/{id}` include `sdk_attempts`; interfața le afișează în panoul rezultat.
Istoricul apelurilor include și intrări `SDK`, chiar dacă operația finală eșuează.
Încercările sunt șterse împreună cu operația la ștergere sau expirarea retenției.

## Jurnal de evenimente

**Debug eCard → Evenimente în timp real** (`/debug/ecard/events`) este o pagină
separată de operațiile și diagnosticul eCard, disponibilă local și prin WSM.
Pagina de loguri nu pornește citiri la inserarea cardului și nu solicită PIN.
Include buton de afișare live, filtru text și
selector pentru tupla contractuală exactă: cod furnizor (`cif`), CUI (`cui`),
număr (`number`), data contractului (`date`), CAS (`house`), tip furnizor
(`provider_type`). Fiecare eveniment nou asociat unui job salvează `operation`
și `contract` la nivelul evenimentului, din cererea originală a jobului și cu
verificarea proprietarului. Același snapshot este transmis live prin WSM și
păstrat criptat în istoric. Selecția curentă din UI nu modifică atribuirea.
Evenimentele hardware fără job și evenimentele vechi fără snapshot sunt marcate
„Fără contract asociat”; nu li se atribuie ultimul contract folosit. Selectorul
filtrează lista încărcată în browser (maximum 1.000 de evenimente), fără să
modifice retenția existentă sau să migreze retroactiv evenimentele vechi.
`GET /api/ecard/events?after=0` returnează până la 100 de evenimente în ordine,
cu `items` și `cursor`; următoarea cerere folosește cursorul drept `after`.
La afișare live, interfața verifică evenimentele la fiecare secundă și păstrează
ultimele 1.000 în pagină. Baza stației păstrează ultimele 5.000 de evenimente
criptate. Un payload peste 64 KiB este înlocuit în jurnalul global/live cu o indicație către
raport. Copia păstrată pentru raportul operației conține întregul eveniment. Interogarea jurnalului nu generează intrări în istoricul apelurilor.

Pe Windows, un monitor PC/SC verifică la fiecare secundă cititoarele și prezența
cardului fără a deschide o sesiune SDK sau a solicita PIN. Funcționează și între
operații. Detectează conectarea/deconectarea cititorului, introducerea/scoaterea
cardului și indisponibilitatea/restabilirea monitorizării. Starea inițială este
marcată `initial_snapshot`; schimbările mai scurte decât intervalul de sondare
pot să nu fie observate. Evenimentele fizice sunt vizibile utilizatorilor
autentificați ai stației; evenimentele operațiilor apar numai proprietarului lor.

În timpul operațiilor, hostul transmite schimbările de stare card, editare pe
terminal, autentificare și comunicare UM expuse de SDK, starea inițială a sesiunii
și începutul/finalul solicitării tokenului (fără token). Evenimentele opționale
neexpuse de o bibliotecă sunt marcate `event_unavailable`. Workerul înregistrează
începutul/finalul operațiilor și apelurilor, rezultatele și încercările SDK.
Nu se capturează PIN-uri, tokenuri, chei, APDU-uri sau traficul UM brut. Stările
SDK sunt păstrate în forma disponibilă în biblioteca respectivă.

## Rezultate lângă apel și certificate expirate

Panoul rezultatului operației include apelurile, răspunsurile și evenimentele
corelate prin ID-ul jobului, actualizate automat. Filtrul selectează erori sau
informări; limita permite 10/25/50/100 mesaje. Curăță afișarea apelului elimină
doar datele din panou, fără ștergerea istoricului serverului sau anularea jobului.
O operație nouă pornește cu panoul curățat. Afișarea live pornește automat în Debug.

Verificarea CMS raportează separat `cryptographic_valid`, `certificate_valid_now`,
perioada certificatului și, când există, `certificate_valid_at_signing_time`.
`signing_time` este atributul semnat, nu o marcă temporală de încredere
(`signing_time_trusted: false`). `valid` necesită semnătura corectă și certificatul
valabil la data declarată a semnării, sau acum dacă atributul lipsește.
Un certificat expirat la data semnării produce `certificate_outside_validity_period`,
chiar dacă `cryptographic_valid: true`. Verificarea matematică nu schimbă certificatul
original, cheia, atributele semnate sau conținutul. Lanțul, revocarea și acceptarea
CNAS rămân neverificate. Interfața explică separat cele două rezultate.

## PIN pe durata prezenței cardului

PIN-ul introdus în browser, dacă autentificarea nu a dat eroare, este reutilizat
între operații și SDK-uri pentru autentificarea aceluiași card, de același utilizator.
Se reutilizează și când wrapperul cere autentificarea de mai multe ori în același
apel (de exemplu la pregătirea semnării unui batch), înaintea răspunsului final,
dacă nu s-a raportat o eroare de PIN/autentificare și continuitatea este păstrată.
Este păstrat exclusiv în memorie; nu apare în baze de date, istoric sau evenimente.
Se șterge la retragere/schimbare card, pierderea continuității cititorului,
monitor indisponibil, PIN incorect, autentificare respinsă, card blocat sau oprirea aplicației.
Continuitatea se verifică prin cititor, ATR, contorul Windows PC/SC și generația
monitorului, inclusiv înainte și după introducerea manuală. Valoarea zero a
contorului este acceptată; nu reprezintă o eroare PC/SC. Dacă verificarea nu
este posibilă, PIN-ul trebuie reintrodus. Un PIN introdus în timpul unei retrageri
nu poate reactiva memoria invalidată.

Schimbarea/resetarea PIN-ului și activarea cer introducere explicită și golesc
PIN-ul memorat. Solicitările wrapperului CNAS pentru modificarea PIN-ului sunt
tratate separat de autentificare. PIN-ul tastaturii cititorului nu este disponibil
aplicației pentru reutilizare. Evenimentele `pin_required` și `pin_reused` indică
solicitarea manuală, respectiv reutilizarea; niciunul nu conține valoarea PIN-ului. `pin_required`
include `input_kind` și `reason`: `no_cached_pin`, `card_continuity_unavailable`
sau `explicit_input_required`. Câmpul `continuity_error` păstrează eroarea
concretă PC/SC când verificarea continuității nu poate fi efectuată.
Hostul emite `reader_selected` cu numele fizic ales de SDK; verificarea PIN-ului
folosește acest nume, inclusiv când configurația conține doar modelul cititorului.
Pentru hosturi vechi, un model este rezolvat numai dacă identifică un singur cititor.
Câmpul `reader` din `pin_required` indică numele folosit la verificare.


## Inițializarea cardului înaintea citirii

SDK-ul poate iniția autentificarea automat, pe un fir separat, la notificarea
introducerii cardului. Prezența fizică și `TerminalConectat=True` nu înseamnă că
această etapă s-a terminat. Hostul se abonează la notificarea SDK de introducere
a cardului numai după terminarea pregătirii tokenului și profilului. Această
abonare poate declanșa ea însăși autentificarea automată pentru un card deja
introdus. Evenimentul `card_notifications_attached` indică profilul pregătit;
`ProfilId` este inclus și în starea sesiunii. După obținerea tokenului, înainte de `read`, pregătirea
`sign` sau `certificates`, hostul sincronizează finalizarea notificării prin metoda
SDK `SchimbareStareCardInTerminal`, care folosește aceeași blocare ca notificarea
asincronă și suprimă notificările duplicate. Nu pornește citirea în paralel cu
această autentificare. Dacă metoda nu există în SDK, emite
`card_initialization_sync_unavailable` și păstrează comportamentul acelui SDK.

Evenimentele `card_initialization_wait` și `card_initialization_finished` arată
etapa, codul și starea finală. Un cod negativ de autentificare nu este transformat
în succes pe baza stării `AUTENTIFICAT_OFFILINE`: SDK-ul poate seta această stare
înainte să returneze o eroare. Pentru wrapper, evaluarea și reparațiile permise
rămân delegate bibliotecii CNAS originale. Un eșec rămas este returnat fără o
nouă autentificare automată în aceeași sesiune.

## SDK oficial și wrapper CNAS distincte

| ID configurare/API | Etichetă | Execuție |
|---|---|---|
| `2.0.0.4` | SDK (2.0.0.4) | SDK din documentația oficială, cu recuperările CNAS în adaptor |
| `cnas-wrapper-1.0.0.0` | CNAS (2.0.0.4) | DLL-ul original Cnas.Ceas.SmartCard.Novensys, cu SDK-ul său |

Cele două copii Ceas.eCard.SDK.dll au același SHA-256, verificat prin manifest;
diferența este adaptorul folosit. Identitatea reală apare în `sdk_identity`:
modul, AssemblyVersion și SHA-256 SDK, versiunea și SHA-256 wrapperului. Hostul
raportează separat `host_version`.

Toate SDK-urile directe păstrează adaptările inspirate din analiza CNAS, în măsura
în care versiunea expune membrii necesari: extinderea listei de răspunsuri UM pentru
offline, token local numai pentru erorile UM permise și cu înrolare/profil 2,
refresh de token cu o singură repetare a citirii, recitirea CID după autentificare,
rezultate parțiale și tratarea separată a certificatelor. Continuarea offline nu
cere activarea firewallului. Lipsa unui membru opțional este diagnosticată. Nu se
repetă semnarea/scrierea cu rezultat incert și nu se transformă PIN invalid în succes.

Varianta CNAS încarcă și apelează DLL-ul original `Cnas.Ceas.SmartCard.Novensys.dll`,
AssemblyVersion 1.0.0.0, cu SDK 2.0.0.4. Utilizează implementarea originală pentru
GetToken, EvaluateOperationResult, interceptorul offline, ComputeHash și operațiile
explicite; recuperările acestuia nu sunt înlocuite cu cele din adaptorul direct.
Wrapperul poate efectua reparații de stare/PIN în timpul evaluării, conform CNAS.

Adaptorul furnizează sesiunea și contractul jobului către contextul CNAS. Nu
pornește interfața desktop CNAS și nu folosește auditul/cache-ul pacientului sau
baza SQL CNAS. `ReadData`/`WriteData` desktop fac și traduceri prin acea bază; pentru
citire/scriere apelăm evaluatorul real al wrapperului în jurul apelului SDK și
păstrăm datele/codurile brute. Recitirea CID din `ServiceReadData` desktop nu este
invocată separat. Semnarea cu certificatul MAI explicit este raportată incompatibilă
pe calea wrapper care nu expune o metodă MAI distinctă; SDK-urile directe rămân
selectabile. Verificarea identității, continuitatea cardului și verificarea CMS
rămân în hostul WiseMED.

Configurațiile existente își păstrează ordinea explicită; noua variantă poate fi
adăugată în Setări. Configurația implicită nouă include ambele variante. Compilarea
și testele cu sesiuni simulate nu certifică încă funcționarea wrapperului original
pe Windows/card/UM: proba fizică trebuie să confirme încărcarea dependențelor,
inițializarea contextului CNAS și operațiile efective.

## Explicații ale erorilor și versiuni

Răspunsurile de eroare, rapoartele și evenimentele WSS includ `code`, un
`error_code` stabil pentru identificarea problemei și `message` în română.
Același tip de eroare are același cod în toate aceste canale. Codul identifică
tipul problemei; `operation_id` identifică execuția concretă.

De exemplu, un terminal selectat care nu este detectat produce:

```json
{
  "code": "selected_reader_not_connected_or_supported",
  "error_code": "ECARD_SELECTED_READER_NOT_CONNECTED_OR_SUPPORTED",
  "message": "Terminalul de citire carduri selectat nu este detectat"
}
```

Pentru erorile CNAS, `code` rămâne `sdk_error`, `sdk_code` păstrează valoarea
originală (de exemplu `-11`), iar `error_code` distinge codurile SDK (în acest
caz `ECARD_SDK_11`). Detaliile originale rămân în `detail`, `diagnostics` sau
`transport_error`. Erorile HTTP păstrează și câmpul `error` existent pentru
compatibilitate. Erorile joburilor au și `error_message`. Un eșec intern
necunoscut primește o explicație generală, cu detaliile originale disponibile,
fără atribuirea unei cauze neverificate.

Mesajele rapoartelor istorice sunt normalizate la citire. UI-ul local și
integrarea WiseMED afișează mesajul împreună cu codul erorii.

`GET /api/ecard/health` include permanent `versions`: `app_version`,
`ecard_host_version`, `ecard_host_sha256`. Interfața le afișează în antet.
Când `logging.verbose_level` este exact 5, aceste metadate sunt adăugate și la
celelalte răspunsuri ale modulului, inclusiv erori, plus antetele
`X-ECard-App-Version`, `X-ECard-Host-Version`, `X-ECard-Host-SHA256`.
La celelalte niveluri nu sunt adăugate răspunsurilor obișnuite.

La compilarea prin releasectl/update-server, versiunea detectată în executabilul
Go este transmisă scriptului de compilare C#. `AssemblyInformationalVersion`
(ProductVersion) și `ECardHost.exe --version` conțin exact aceeași versiune.
Nu se folosește o valoare manuală din sursa hostului. Buildurile directe fără
versiune explicită sunt marcate `dev`. Scripturile acceptă versiunea ca al doilea
argument pentru build-host.sh și ca `-Version` pentru build-host.ps1.

Versiunea hostului instalat este citită din executabilul real, separat de aplicație;
un host vechi fără comandă de versiune este marcat necunoscut, nu etichetat cu
versiunea aplicației. SHA-256 identifică fișierul efectiv. Cache-ul se invalidează
când se schimbă calea, dimensiunea sau timpul de modificare al executabilului.

## Inițializarea wrapperului CNAS pe Windows

Varianta CNAS rulează hostul pe un fir STA, asemenea entrypointului aplicației
CNAS decompilate. SDK-urile directe păstrează modelul lor de execuție. Înainte de
fiecare pas de bootstrap se emite `cnas_wrapper_initializing`, cu `step` și
`apartment_state`: load_assembly, resolve_context_type, construct_cnas_context,
initialize_cnas_shell (înaintea constructorului), construct_provider, attach_session,
construct_cnas_interceptor.

Un Win32Exception păstrează mesajul Windows în `response.error.message` și include
`response.error.diagnostics`: native_error_code, native_message,
initialization_step, apartment_state, exception_chain și stack_frames (numai numele metodelor,
fără argumente/PIN/token sau căi de sursă). Astfel o eroare de inițializare nu este
confundată cu eșecul citirii cardului ori cu lipsa drepturilor de administrator.
Alegerea STA aliniază hostul cu aplicația originală; nu demonstrează singură cauza
unui Win32Exception fără cod nativ. Este necesară verificarea pe Windows.

Un Win32Exception de la baza lanțului poate avea stack gol dacă a fost construit
ca inner exception, fără să fie aruncat direct. exception_chain păstrează toate
excepțiile de învelire și type_name pentru TypeInitializationException; stack_frames
folosește cel mai profund stack disponibil. Mesajele de bootstrap sunt limitate
la 2.048 de caractere/excepție, iar constructorul nu a primit încă cereri de token
sau citire. Inițializarea statică originală Simavi.Applications.Shell.Host este
executată explicit în pasul initialize_cnas_shell, înaintea constructorului care
ar accesa oricum Host.Container. Nicio dependență care eșuează nu este ocolită.

## Provider de credențiale pentru wrapperul independent

Constructorul NovensysSmartCardContext rezolvă ICredentialsProvider din
Host.Container. Dacă nu există înregistrarea implicită, creează
HttpsCredentialsProvider; SetupDefaults citește CommonContext.GetActivationKey
și adresele serviciilor din SQL-ul aplicației CNAS. O eroare Shared Memory/233
în acest punct este o eroare de autentificare SQL înaintea operației pe card.

Adaptorul înregistrează în pasul register_standalone_credentials o instanță
construită normal, derivată din AbstractCredentialsProvider original, prin
interfața și RegisterInstance originale Unity. Astfel constructorul original nu
mai intră în fallback-ul SQL. Contextul, interceptorii, GetToken,
EvaluateOperationResult și ComputeHash rămân implementările originale CNAS.
GetToken pentru eCard folosește contractul ProviderData și sesiunea/enrolarea SDK,
nu credențialele HTTPS SIUI. Metodele HTTPS neconfigurate produc explicit
NotSupportedException; nu se furnizează parole, certificate sau tokenuri fictive.
Evenimentul cnas_credentials_configured confirmă înregistrarea. Testele verifică
fallback-ul SQL într-un fixture și înregistrarea/Resolve cu DLL-urile originale
Microsoft.Practices.Unity și Cnas.Siui.WebServices. Rularea completă a citirii cu
wrapperul original necesită în continuare verificarea pe Windows și hardware.


## Exemplu WiseMED: fișe și semnare din browser prin WSS

[Exemplul complet și pagina de test WSS](../../../../wsm-server/docs/ecard-wss-workflows.md)
folosesc SDK-ul WSM existent, evenimentele fizice ale cardului și operațiile
asincrone. Acoperă creare fișă la introducerea cardului și semnare automată dintr-o
fișă existentă cu identitate CNP/CID verificată. Callbackurile de business se leagă
la backendul WiseMED; pagina de test folosește fișe simulate, fără salvare clinică.

### Categorii pentru evenimente live

Abonamentul existent `POST /api/ecard/events/subscribe` (cu `hardware: true`
pentru PC/SC) livrează `ecard.event`. Atât anvelopa WSM, cât și obiectul
`data` au acum `type` și `subtype`. `subtype` este numele existent al
evenimentului; `source` și `event` rămân compatibile cu clienții existenți.

- `pcsc`: inserare/retragere card, conectare/deconectare cititor, monitorizare.
- `operation`: acceptare, pornire și terminare operație.
- `authentication`: solicitare/reutilizare PIN și schimbări de autentificare.
- `um`: comunicare UM, inclusiv cererea de token și schimbarea stării conexiunii.
- `sdk`: apeluri și celelalte diagnostice SDK.

Exemplu: `{"event":"ecard.event","type":"pcsc","subtype":"card_inserted","data":{"type":"pcsc","subtype":"card_inserted","source":"pcsc","event":"card_inserted"}}`
(câmpurile obișnuite de identificare și timp sunt omise în exemplu).
Operațiile rămân izolate după principalul autentificat; abonarea nu conferă
acces la operațiile altui utilizator. Reconectarea recuperează evenimentele
prin cursorul `GET /api/ecard/events?after=...`.

### Citire automată și PIN

În pagina de operații deschisă, un eveniment fizic nou `card_inserted`
pornește o citire folosind contractul completat și dialogul PIN existent.
Pagina de setări nu pornește citiri. Evenimentele istorice și copiile corelate
cu un job nu pornesc operații. Citirea nu întrerupe o operație deja activă în
pagină și este ignorată pentru alt cititor decât cel selectat. ID-ul operației
este derivat din ID-ul evenimentului pentru a evita repetarea din mai multe
file ale aceluiași utilizator. Fără GUI deschis, monitorizarea continuă, dar
serviciul nu deschide un dialog PIN; un client WSM poate implementa același
flux folosind evenimentele și API-ul de operații.

PIN-ul rămâne exclusiv în memoria serviciului, asociat utilizatorului și
continuității cardului. Retragerea cardului, deconectarea cititorului,
pierderea monitorizării și oprirea aplicației îl invalidează. Un răspuns de
PIN incorect/blocat șterge cache-ul și oprește fallback-ul către alt SDK,
inclusiv pentru citiri. Următoarea operație solicită din nou PIN-ul.

### Închiderea solicitării PIN dintr-un browser WSM

GUI-ul local nu este obligatoriu pentru operațiile pornite de un client WSM.
Clientul se abonează înainte să pornească operația. La `ecard.event` cu
`type: "authentication"` și `subtype: "pin_required"`, anvelopa include:

- `status_path`: `GET /api/ecard/jobs/{id}`, pentru `pin_request.prompt` și
  `pin_request.challenge` curente;
- `reply_path`: `/api/ecard/jobs/{id}/pin`, cu `reply_method: "POST"`.

Browserul afișează dialogul propriu și trimite prin același API bridge WSM
`{"challenge":"<challenge curent>","value":"<PIN introdus>"}` la `reply_path`.
Serviciul reia operația aflată în `waiting_pin`; GUI-ul local nu trebuie să fie
deschis. Challenge-ul este de unică folosință, iar răspunsurile expirate sau
duplicate primesc HTTP 409. După reconectare, clientul citește starea curentă,
nu răspunde automat unei notificări istorice. Challenge-ul și PIN-ul nu sunt
incluse în istoricul evenimentelor. Accesul necesită același principal WSM care
a creat operația; simpla abonare la evenimente hardware nu permite răspunsuri
la operațiile altor utilizatori sau la cele ale unui utilizator local.

Exemplul `wsm-server/examples/browser/ecard-workflows.js` implementează deja
introducerea PIN-ului în browser prin callback-ul `requestPIN` și trimiterea
răspunsului prin WSM, cu verificarea stării operației prin polling.

### Live debug verbosity

`PUT /api/ecard/debug/verbosity` with `{"verbose_level":1}` (integer 1–5)
requires an authenticated administrator (`api:admin` over WSM). It persists the
existing logging setting and applies it without restarting the utility or WSM.
Response: `{"ok":true,"verbose_level":1}`. Level 5 enables detailed live SDK
messages; lower levels retain hardware, PIN-required and operation-finished
notifications. Correlated duplicate hardware and intermediate SDK events are
omitted from both WSM and the local live events log. Stored operation reports
retain diagnostic details. Errors are still reported.

WiseMED: `await wmPIASECard.changeDebugVerbosity(5)` changes the selected terminal
and then the browser console after acknowledgement; use `1` to restore minimal
logging. Direct assignment to `wmPIASECard.verboseLevel` affects only the browser.
The new endpoint requires an updated PIAS eCard binary.

The minimal live stream also includes operation_accepted, session_state,
StareComunicatieCuUMSchimbata, StareAutentificareSchimbata and cnas_offline_token.
These are functional state notifications for the WiseMED card icon, available
without enabling detailed SDK debug. The browser derives communication activity
from pending operations and resets UM state on card removal/disconnection.

### Liste de contracte și pacienți pentru Debug

`GET /api/ecard/debug/profiles` întoarce `{items:[...]}`. `POST` salvează
`{kind:"contract",contract:{cif,cui,number,date,house,provider_type}}` sau
`{kind:"patient",patient:{cnp,cid,card_number,last_name,first_name}}`.
`DELETE` primește `{kind,id}`. Toate cer drepturi de administrator. Încărcarea
în formular nu execută operații pe card și nu păstrează confirmarea mutațiilor.

Profilele sunt criptate în baza SQLite a utilitarului (`debug_profiles`), nu
limitate la localStorage și nu eliminate de retenția joburilor. Identitatea
completă a contractului deduplică intrările; pacientul se identifică prin CID
(sau CNP dacă CID lipsește). CNP/CID/card sunt șiruri, fără conversie numerică.
Datele parțiale citite ulterior nu șterg numele/numărul cardului deja memorate.

Salvarea automată a contractului are loc exact la evenimentul hostului
`um_token_request_finished` cu `received:true,offline:false`: succesul
**ObtineToken**, nu conectarea WSM, starea jobului ori simplul `open.OK`.
Contractul rămâne salvat dacă un pas ulterior al citirii/semnării eșuează.
Fallback-ul offline nu este considerat validare online. Nu se persistă tokenul,
PIN-ul sau provocarea PIN. Pacienții sunt proiectați numai din răspunsuri `read`
reușite (A1/B1/B2/B4/C1); un contract poate fi salvat și manual pentru teste.

Administratorul local vede profilele tuturor apelanților acestui utilitar,
inclusiv cele provenite din API/WSM, deduplicate. Un administrator remote WSM
poate lista/șterge numai profilele propriei identități tenant+subject. Debugul
local reîncarcă listele la 5 secunde, la finalul operațiilor și la apăsarea
„Actualizează listele”; reîncărcarea nu înlocuiește câmpurile nesalvate.
Endpointul și salvarea automată necesită actualizarea binarului utilitarului.

### Obține token explicit din Debug

Selectați „Obține token (ObtineToken)” în Operații și executați folosind contractul
completat sau încărcat din listă. API: `POST /api/ecard/operations` cu
`{"request":{"operation":"token","contract":{"cif":"…","cui":"…","number":"…","date":"2026-01-01","house":"…","provider_type":"…"}}}`.
Folosește cititorul și înrolarea existente, fără cerința de card introdus, fără
citire/autentificare a cardului după ObtineToken. Rezultatul reușit conține `received`, `offline`, `state` și `token`, afișat în
rezultatele Debug. Tokenul nu este inclus în lista contractelor; rămâne în rezultatul
criptat al jobului până la ștergerea/expirarea acestuia. Istoricul și evenimentele
maschează tokenul. Un token absent sau offline
produce `online_token_required`. Contractul este salvat automat la succes online.
Necesită actualizarea utilitarului și a hostului ECardHost; nu doar refresh UI.

La succesul ObtineToken se păstrează în profilul contractului și `enrollment_files`:
denumirile TDX calculate folosind identitatea contractului, numele stației și
endpointul UM rezolvat efectiv de SDK. Lista acumulează denumirile fără duplicate
și rămâne intactă la salvarea manuală ulterioară a contractului. Este afișată la
selectarea contractului în Debug; nu copiază conținutul fișierelor de înrolare.


## Verificarea CMS cu cardul curent și comparația migrării TDX

În Debug → Verificare semnătură CMS / PKCS#7, butonul „Verifică semnătura cu
cardul curent introdus” citește proaspăt certificatul printr-o operație
`certificates`, folosind cititorul și contractul configurate. Selectați Asigurat /
CEAS sau MAI în secțiunea verificării. Dialogul PIN existent este folosit dacă
SDK-ul cere autentificare. Nu se semnează din nou și nu se transmite CMS-ul la CNAS.

Hostul returnează `selected_signing_certificate` în datele operației `certificates`:
certificatul X.509 DER Base64 selectat prin aceeași funcție folosită la semnare.
Schimbarea cardului în timpul citirii produce eroare. UI trimite certificatul la
`POST /api/ecard/sign/verify`, împreună cu o copie a textului și semnăturii de la
apăsarea butonului. Nu reutilizează certificatul sau cheia introduse manual.
Necesită actualizarea aplicației și a hostului ECardHost. Hosturile vechi fără
acest câmp nu pot confirma verificarea cu cardul.

`cryptographic_valid` confirmă semnătura și conținutul exact. Valabilitatea în timp
este separată; `signing_time` nu este o marcă temporală de încredere. Lanțul CA,
revocarea și acceptarea CNAS rămân neverificate. Rezultatul UI include
`certificate_source: current_card` și `certificate_job_id` pentru citirea folosită.

Pentru comparație folosiți același card, certificat, text și encoding:
1. Calculator vechi + TDX original + software original CNAS.
2. Calculator vechi + TDX original + WiseMED.
3. Calculator nou + TDX migrat + software original CNAS.
4. Calculator nou + TDX migrat + WiseMED.

Toate cele patru semnături ar trebui să se verifice cu același certificat și să
indice aceeași `signer_certificate_sha256`. Base64 poate diferi din cauza
atributelor semnate, inclusiv data semnării. Nu normalizați spații, linii sau
zecimale înainte de verificare.

Migrarea păstrează conținutul criptat TDX și schimbă numele fișierului conform
identității destinației. Verificarea CMS nu validează înrolarea terminalului.
Obținerea unui token online cu contractul original pe calculatorul nou verifică
suplimentar autentificarea, dar acceptarea serviciului semnat se confirmă numai
prin răspunsul CNAS la fluxul respectiv.

### Certificatul semnatarului în rezultatul semnării

Fiecare rezultat reușit de semnare poate include acum `signer_certificate`,
certificatul X.509 DER în Base64 capturat de host de pe cardul identificat:

```json
{"id":"serviciu-1","ok":true,"signature":"CMS_DER_BASE64","signer_certificate":"CERTIFICAT_X509_DER_BASE64"}
```

`signature` rămâne șirul CMS original. ECardHost verifică semnătura cu certificatul
fixat în sesiune și exportă exact acel certificat, nu unul arbitrar din CMS.
Unele SDK-uri CNAS omit certificatele din CMS; consumatorul poate astfel verifica
independent semnătura criptografică și conținutul exact. Acest câmp nu certifică
în sine încrederea lanțului CNAS, revocarea OCSP/CRL ori acceptarea serviciului.
Rapoartele vechi rămân lizibile, dar fără certificat în raport/CMS nu permit
verificarea independentă completă. Actualizați atât aplicația Go cât și hostul.

## Diagnostic PIN și sesiune SDK persistentă

În „Biblioteci și terminal” puteți activa „Păstrează sesiunea SDK până la scoaterea
cardului” (`keep_session_until_card_removed: true`, implicit `false`). Se aplică
imediat după salvare. Pentru SDK-urile directe, inclusiv 2.0.0.4, procesul host și
sesiunea autentificată pot fi reutilizate între joburi `read`, `certificates` și
`sign`. Wrapperul CNAS păstrează ciclul de viață anterior. Un host vechi care nu
anunță capabilitatea `session_reusable` nu este păstrat.

Reutilizarea cere același utilizator, contract complet, rol de certificat, SDK și
configurare, precum și continuitate PC/SC verificabilă. Monitorul verifică sesiunea
inactivă o dată pe secundă; la retragere/reintroducere, deconectare sau monitor
indisponibil o închide. Continuitatea este reverificată înainte de următorul job;
hostul verifică generația cardului și certificatul, apoi revalidează identitatea
pentru fiecare job de semnare. Schimbarea contextului, salvarea setărilor,
operațiile de modificare, anularea și erorile închid sesiunea. Un resume eșuat nu
reexecută automat operația și nu încearcă alt SDK. O sesiune păstrată rezervă
cititorul pentru acest serviciu; pentru alte aplicații dezactivați opțiunea.
PIN-ul tastat pe cititor nu este extras sau memorat de aplicație. Păstrarea
sesiunii nu garantează că SDK-ul/cardul nu va solicita o nouă autentificare.

Raportul complet al operației conține întotdeauna evenimentele de diagnostic;
în fluxul live detaliat se văd la nivelul de debug 5:
- `host_command_started`: sesiune host, număr comandă, acțiune și ID element.
- `sdk_method_started` / `sdk_method_finished`: metodă SDK, durată și stare de
  autentificare înainte/după; `returned_without_exception` indică doar revenirea
  fără excepție, nu succesul codului de rezultat SDK.
- `pin_browser_requested` și `pin_terminal_input_changed`: contextul solicitării
  în browser sau schimbării modului de editare al tastaturii; `input_kind`
  distinge autentificarea de schimbarea/resetarea PIN-ului.
- `authentication_state_changed`: schimbarea stării SDK.
- `session_retained`, `session_reused`, `session_closed`: decizia de păstrare și
  motivul închiderii; reutilizarea leagă jobul anterior prin `previous_job`.

Câmpurile `host_session_id`, `command_sequence`, `item_id`, `phase`, `stage` și
`elapsed_ms` permit corelarea. Fazele `before_signature_card_check`, `sign_payload`
și `after_signature_card_check` disting verificarea certificatului de semnare.
Nu sunt înregistrate PIN-uri, tokenuri, argumente SDK sau APDU-uri brute.

Analiza DLL-ului distribuit 2.0.0.4: `ComputeHash` solicită autentificare explicită
când starea este `NEAUTENTIFICAT` sau `AUTENTIFICARE_ESUATA`; `CitesteCertificate`
returnează certificatul din cache când acesta există. Prin urmare logul trebuie
să identifice schimbarea stării, nu să presupună că fiecare citire de certificat
produce un nou PIN. Comportamentul ACS ACR83U necesită validare pe dispozitiv.


## Persistent fast signing setting

`settings.fast_signing` (default false) is now authoritative. Enable “Semnare rapidă — reutilizează certificatul cardului de sănătate” in Settings and save. Applies immediately to subsequent compatible signing jobs, including WSM/WiseMED and Debug. No per-request checkbox is needed; a legacy request flag cannot enable the feature when the saved setting is off. Other SDKs and MAI use the standard path; the host still rejects unsupported health-card models or an unverified 2.0.0.4 binary. Settings cannot change during queued/running jobs.

The optimized path uses vendor SHA256/RSA signing and CMS construction helpers, with identical input bytes. Every result is decoded with SignedCms, checked for exact content, and cryptographically verified against the pinned certificate before success. CMS remains decodable; signatures are not guaranteed byte-identical across invocations (e.g. signed attributes). The WS2 26-item test completed without signature errors. PIAS business acceptance is a separate validation not established by that local test.

## Optional local cryptographic verification

Saved setting `skip_signature_verification` defaults to false. When enabled explicitly, the host skips only SignerInfo.CheckSignature during signing; CMS decoding, exact signed-content comparison, one-signer constraint, signer identity and card continuity checks remain. Does not affect the separate `/sign/verify` endpoint. Applies to subsequent signing jobs through local API and WSM; worker overrides request-level preferences from saved settings.

New host results and persisted signing items carry `signature_verified: true` when the check passed, or `false` when omitted. Missing on legacy hosts means not reported, never implicitly verified. `ok: true` alone must not be interpreted as cryptographic verification when this setting is enabled. Altered cryptographic signatures may be returned when verification is skipped; content/format mismatches still fail. CMS encoding and signing algorithm are unchanged.

## Shared terminal PIN interaction

Health capabilities: `shared_pin_requests`, `automatic_read_claim`,
`cancel_operation` (boolean). Existing owner-scoped job/report APIs are unchanged.

Authenticated users allowed to access this terminal may `GET /api/ecard/pin-requests`.
The response is `{items:[{job,request_id,challenge,prompt,mode,reader}]}`; the array is
empty when no input is pending. `mode` is `software` or `keypad`. This intentionally
shares only the physical input interaction across authorized terminal clients,
including local Debug, without sharing another owner's medical report.

- `POST pin-requests/{job}/pin`: `{request_id,challenge,value}`. Only software input
  accepts a value; exactly one concurrent submission succeeds. Stale input is 409.
- `POST pin-requests/{job}/cancel`: `{request_id}` cancels the active request/job.
- WSM `pin_required` / `pin_request_closed` are delivered to hardware subscribers,
  irrespective of diagnostic verbosity. Both carry a non-secret `request_id`;
  closure has a `reason`. No PIN or challenge is included in events or history.
- Closing an interface in response to `pin_request_closed` must not send `/cancel`.
  Poll the active list after reconnect and as fallback for lost WSM events.
- Keypad events originate from the host's terminal input state, with explicit
  `active` and `keypad` fields; keypad input is never requested in a software field.

`POST operations` optionally accepts `auto_read_event` (the current global PC/SC
insertion event ID). Only `read` accepts it. The first claim queues the read;
identical requests by the same owner follow its job; other observers receive
`{observed:true}` without a job/report ID. Local Debug defers to active WSM hardware
subscribers. Expired insertion IDs return 409.

`POST operations` also accepts `cancel:true` with the exact original operation ID,
request and items. It cancels remaining work or durably creates an already-cancelled
operation if submission has not arrived yet. Later submission of that UUID never
executes it. Card removal cancels queued work and PIN input, invalidates remembered
PIN/session state, and stops a signing batch after retaining any already-started
signature's confirmed result. A transport failure during a signature may still
produce `unknown`; it must not be blindly replayed.

### Event delivery recovery and host cancellation

`POST /api/ecard/events/subscribe` also returns `cursor` (the subscription boundary),
`event_delivery` (`queued`, `unavailable`, or `unverified`) and
`event_delivery_error`. The optional routing probe checks WSM's ACK, not browser
processing. Consumers replay `GET /api/ecard/events?after=<cursor>` and deduplicate
by event ID; renewal must not advance a consumer's replay cursor or skip missing
messages. Old hardware states must not overwrite newer pushed states.

The Go host bridge now requests SDK `Stop` through a private local control file
before terminating ECardHost. The control file is independent of stdin, which may
be blocked waiting for PIN. A 1500 ms termination fallback remains for unresponsive
SDKs. This requires updating both the Go executable and ECardHost; a WiseMED JS
update alone cannot reset the physical reader. A physical keypad removal test is
still required to verify vendor/driver behavior; process termination alone does
not establish that the reader display reset.

### Identity-card signing and health-card optimizations

The host selects certificate reuse only for an actual EHC card and a non-MAI
certificate. A CI (including RO_EID) uses the standard SDK signing method even
when `reuse_signing_certificate` is enabled. `skip_signature_verification` is
also ignored for CI/MAI, retaining full CMS verification. Selection happens before
signing; errors after signing starts never trigger a second signing attempt.
Explicit MAI requests normalize both optimization flags off at API validation.

## Mod de test fără hardware

Implicit dezactivat (`modules.ecard.test_mode: false`). În **Setări eCard**, numai
super-adminul WiseMED (`user_type=-1`) autentificat local poate modifica opțiunea
„Mod de test”. Setarea se persistă și se aplică imediat când nu există operații
în coadă sau în execuție. Un administrator obișnuit sau un principal WSS cu
`api:admin` nu poate modifica `test_mode`; celelalte setări îl păstrează dacă este
omis din cerere.

Cu modul activ, operațiile `sign` acceptă identitatea solicitată fără card,
certificat, SDK, PIN sau apel UM-CEAS. Pentru fiecare text exact primit se întoarce
`test-` urmat de MD5 hexazecimal lowercase al octeților UTF-8, fără normalizare.
Exemplu: `abc` → `test-900150983cd24fb0d6963f7d28e17f72`.
Rezultatul include `test_mode:true`, `signature_verified:false`, iar raportul
indică `used_sdk:"test"`. Aceste valori sunt marcaje de test, nu CMS.
Contractul, identificatorii, limitele și validarea codificării cererii rămân cele
ale API-ului existent. Nu este necesară inserarea simulată înainte de semnare.

`POST /api/ecard/simulate-card-insert` acceptă JSON
`{"cnp":"123","cid":"CID","card_number":"00042"}` numai în modul de test și
necesită autentificarea obișnuită. Toate cele trei valori sunt stringuri ne-goale,
maximum 128 de octeți. Publică `card_inserted` cu `source:"test"`, `test_mode:true`,
`pin_entered:true` către abonații stației. Nu solicită PIN. `read` întoarce datele
furnizate ca `B4` (CNP), `C1` (CID), `A1` (număr card); `status` indică prezența.
Inserările succesive înlocuiesc identitatea. Identitatea simulată este doar în
memorie și se șterge la schimbarea modului sau repornire. Celelalte operații
hardware sunt refuzate în acest mod.

După selectarea instanței prin SDK-ul WSS:

```js
await wsm.selectECard(statie);
await wsm.simulateCardInsert(cnp, cid, nrCard);
```

Wrapperul `ECardWorkflows.Workflow` expune aceeași metodă:
`await workflow.simulateCardInsert(cnp, cid, nrCard)` după `start()`.
Pentru `reader_name` neconfigurat, cititorul de test este numit `test`.
Modul se dezactivează din aceeași interfață, de către super-admin.
