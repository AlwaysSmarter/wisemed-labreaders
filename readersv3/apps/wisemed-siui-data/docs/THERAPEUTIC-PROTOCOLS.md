# Protocoale terapeutice CNAS

Pagina `/siui-data-protocols`, disponibilă în meniul SIUI Data, permite căutarea,
descărcarea PDF-ului și consultarea textului extras. Administratorii pot încărca
mai multe PDF-uri (procesate pe rând) sau lansa verificarea paginii oficiale
<https://cnas.ro/protocoale-terapeutice/>.

## Documente originale, numai date actuale

Fiecare protocol păstrează paginile originale, inclusiv tabele, imagini și anexe.
Nu se rescrie și nu se regenerează conținutul. Textul extras cu `pdftotext -layout`
se stochează separat pentru consultare prin API. Nu se folosește AI sau OCR.

Baza păstrează **un singur PDF și un singur text actual per cod**, fără versiuni
istorice. Publicarea unui document este tranzacțională: PDF-urile și textele sunt
înlocuite împreună; eroarea unui document nu modifică protocoalele sale. Scanarea
procesează documentele independent și raportează eventualele eșecuri parțiale.
Fișierele temporare se șterg la încheierea procesării. Se păstrează numai starea
ultimei operații și metadatele surselor care contribuie la protocoalele actuale.

Un volum nou înlocuiește volumul cu același identificator (A-C, D-L sau M-V),
inclusiv eliminarea codurilor absente. Pentru alte fișiere, identificatorul este
numele fișierului. Un document mai vechi nu poate suprascrie unul mai nou.
Corecțiile din aceeași dată sunt acceptate dacă diferă conținutul. Pentru două
secțiuni cu același cod, PDF-ul acelui cod include toate secțiunile în ordinea
sursă (exemplu în volumul A-C: B02BD02).

Titlurile se delimitează după `Protocol terapeutic ... cod (...)`. Pentru
FOLLITROPINUM ALFA, TERIPARATIDUM și SOMATROPINUM, titlurile fără cod din
D-L_2026 sunt asociate exact cu G003N, H05AA02 și H011Q, conform listei CNAS din
octombrie 2026. Se folosesc și denumirile exacte neambigue din nomenclatorul
curent. Un titlu DCI necunoscut sau două protocoale pe aceeași pagină opresc
importul; nu se atribuie arbitrar paginile. PDF-urile scanate fără text necesită
pregătire separată. Lista de coduri fără conținut terapeutic nu este importabilă;
scanarea o marchează `index_skipped`.

## Operare

- Instalați Poppler în PATH-ul serviciului: `apt install poppler-utils` pe
  Debian/Ubuntu sau `brew install poppler` pe macOS. Pe Windows instalați o
  distribuție Poppler cu `pdftotext.exe`, `pdfseparate.exe`, `pdfunite.exe` și DLL-urile
  aferente, apoi adăugați directorul în PATH-ul serviciului. Imaginea Docker
  `wisemed-siui-data` include dependența.
- Upload: maximum 256 MiB/PDF. Selectați data publicării, nu data descărcării.
  Pentru o ediție publicată numai cu lună/an folosiți prima zi a lunii; pentru
  cele trei volume OCTOMBRIE 2026, `2026-10-01`.
- Scanarea pornește la cerere, fără programare implicită. Folosește ultima serie
  de volume și documentele publicate ulterior; data se citește din eticheta
  CNAS sau din anul/luna căii URL. Preia numai PDF-uri HTTPS de pe cnas.ro/www.cnas.ro,
  verifică redirecționările și limitează dimensiunile și durata.
- SHA-256 evită reimportul documentelor identice. ETag/Last-Modified sunt folosite
  pentru cereri condiționale, când CNAS le furnizează. Un import eșuat se poate
  relansa. Procesele concurente folosesc un lock PostgreSQL comun.
- `upload_dir` și `import_timeout_minutes` sunt setările SIUI Data existente.
  Spațiul temporar trebuie să poată conține paginile separate; limita cumulată a
  PDF-urilor de protocol dintr-un document este 2 GiB.
- PDF-urile actuale se păstrează în PostgreSQL (`bytea`), astfel că descărcarea
  funcționează și prin altă replică. Schema se migrează automat la versiunea 13.
- Configurați aceeași cheie persistentă `jwt_secret_file` sau `jwt_secret_env`
  pe replici, pentru ca linkurile să rămână utilizabile după restart.

## API

Prefix: `/api/siui-data`. Rutele de administrare și emitere link folosesc
sesiunea sau JWT-ul global SIUI Data existent. JWT-urile limitate la un CUI își
păstrează restricția la serviciile acelui CUI.

| Rută | Acces și rezultat |
| --- | --- |
| `GET protocols?q=...&limit=50&start=0` | Autentificat; `rows`, `totalCount`, `canImport`; metadatele PDF-urilor importate |
| `GET protocols/document?code=A001E` | Autentificat; metadate și `text` extras |
| `GET protocols/download-url?code=A001E` | Autentificat; URL de descărcare valabil 24 ore |
| `GET protocols/download-url?id=...` | Acceptă UUID-ul returnat de `protocols` sau ID-ul numeric al entității `CopaymentListProtocolTherapeutic` |
| `POST protocols/import?sourceDate=2026-10-01` | Administrator, HTTPS; multipart cu un singur câmp `file`, sau `application/pdf` cu `X-Protocol-Filename` |
| `POST protocols/scan` | Administrator, HTTPS; verifică CNAS și importă; fără URL arbitrar |
| `GET protocols/job` | Administrator; ultima operație, progres, rezultate și erori |

`code` și `id` sunt alternative: se furnizează exact unul. `document` acceptă și
`id`. Lipsa unui PDF importat produce 404, chiar dacă există codul în nomenclator.
Upload/scan returnează HTTP 202 cu `data.id`, `status=running` și `statusUrl`.
Urmăriți `protocols/job` până la `ready` sau `failed`. Răspunsurile respectă
contractul SIUI Data `{success:true,data:...}`; listele folosesc `rows` la rădăcină.

```sh
curl -H "Authorization: Bearer $SIUI_TOKEN" \
  -F 'file=@docs/CNAS/ProtocoaleTerapeutice/A-C_2026.pdf' \
  'https://siui.example/api/siui-data/protocols/import?sourceDate=2026-10-01'

curl -H "Authorization: Bearer $SIUI_TOKEN" \
  'https://siui.example/api/siui-data/protocols/download-url?code=A001E'
```

```json
{"success":true,"data":{"id":"<uuid>","code":"A001E","url":"https://siui.example/siui-data-protocol-download?token=...","expiresAt":"<UTC ISO-8601>","expiresIn":86400}}
```

URL-ul semnat poate fi deschis fără sesiune sau alt header de autentificare.
Este valabil până la `expiresAt`; la expirare primește 401. Acceptă GET/HEAD și
returnează `application/pdf`, `Content-Disposition: attachment`, `Cache-Control:
no-store`. Dacă între timp protocolul se actualizează, același link returnează
**forma actuală**, nu documentul vechi. Dacă protocolul este eliminat, returnează
404. Reverse proxy-ul trebuie să expună și `/siui-data-protocol-download` și să
păstreze Host-ul public; TLS terminat în proxy folosește setarea existentă
`trusted_proxies` și `X-Forwarded-Proto`.

## Verificare

```sh
cd readersv3
go test ./modules/siuidata
SIUI_DATA_TEST_DATABASE_URL='postgres://.../postgres?sslmode=disable' \
  go test ./modules/siuidata -run TestProtocol
SIUI_PROTOCOL_PDF_TEST=1 go test ./modules/siuidata \
  -run TestProtocolCNASPDFs -timeout=25m -v
```

Ultimul test folosește volumele locale din `docs/CNAS/ProtocoaleTerapeutice`,
verifică delimitarea fiecărui protocol și compară textul tuturor PDF-urilor
extrase cu paginile corespunzătoare din sursă.
