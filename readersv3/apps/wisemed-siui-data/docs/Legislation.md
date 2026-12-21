# HG 720/2008: set legislativ separat de CNAS

Datele existente din nomenclatoarele SIUI/CNAS nu sunt modificate. HG 720/2008 are
propria rută și propriul snapshot PostgreSQL. Importul înlocuiește integral numai
acest snapshot, într-o tranzacție. Nu se păstrează versiuni legislative vechi.

## Sursa și limitele datelor

Parserul acceptă un PDF Lege5 consolidat complet, cu text selectabil, sublistele
A–E, secțiunile C1/C2/C3/E1/E2 și paginile numerotate. Este necesar Poppler
(`pdftotext`). PDF-urile scanate, paginile lipsă, ratele de compensare absente,
secțiunile incomplete și pozițiile conflictuale sunt respinse înainte de scriere.
Un format diferit necesită un adaptor; nu există extragere aproximativă prin AI.

Consolidarea furnizată de utilizator este datată 21.12.2026 și declară ultimul
amendament la 01.04.2026. Data este metadată a sursei, nu o certificare că nu există
alte modificări legislative. Importul nu descarcă automat texte de pe CNAS.

Se publică **numai poziții active**, fără poziții abrogate și fără completarea
numerelor lipsă. PDF-ul original și paginile sale rămân disponibile ca dovadă.
Poziția A/100 apare identic de două ori în sursă: este publicată o singură dată,
cu avertisment. Medicamentele active fără ATC păstrează `atc: null` și
`atcStatus: not_specified_in_source`; nu primesc un cod presupus.
Codurile ATC scurte sau atipice sunt păstrate exact, fără corecție tacită.

Hotărârea conține denumirea DCI și ATC, **nu un cod DCI distinct CNAS**.
`dciCode` este `null`. `dci` păstrează denumirea și calificările din celulă,
separând doar markerii; `raw` păstrează celula originală. Un ATC nu identifică
univoc toate denumirile, vaccinurile ori prezentările. Nu se face asociere fuzzy
cu nomenclatorul CNAS. `id` identifică poziția în secțiune/grupă/program;
`position` este eticheta textuală extrasă, inclusiv numerele intercalate.

`conditions` reprezintă clauze ale sursei, cu pagină și domeniu, **nu permisiuni
necondiționate de prescriere**. Excepțiile, competențele pediatrice, condițiile
renale, inițierea/continuarea și limitele pe poziții rămân în textul integral.
Regulile legate de marker sunt etichetate prin `marker` și atașate medicamentelor
care au markerul respectiv. `externalDependencies` semnalează trimiterile la
protocoale, Contractul-cadru, ordine ministeriale și contracte cost-volum.
Eligibilitatea pacientului și condițiile prevăzute numai în alte acte nu se deduc.

Compensarea este extrasă din titlul secțiunii. C2 are `percent: null` și baza
`settlement_price_article_2_3_4`, cu art. 2 alin. (3)/(4), nu 100% din prețul de
referință. B include derogarea pentru pensionari; A/B/C1/D includ și regula
condiționată C3. C și E au secțiuni cu baze/rate distincte și nu primesc o rată
unică în răspunsul de grup.

## API

Prefix: `/api/siui-data/legislation/hg-720-2008`.
Autentificarea este cea comună SIUI-DATA. Importul HTTP cere administrator,
HTTPS și aceeași origine pentru cererile din browser.

| Rută GET | Conținut |
| --- | --- |
| `/source` sau rădăcina | Metadate, SHA-256, avertismente, număr de poziții/grupe |
| `/document` | Export integral JSON: sursă, grupe, medicamente, reguli, pagini |
| `/pdf` | PDF-ul original importat |
| `/sublists` | Subliste și secțiuni, compensare, clauze și ID-uri medicamente |
| `/disease-groups` | Grupe/subgrupe de boli și relațiile lor |
| `/programs` | Programe/subprograme, ierarhie, compensare, clauze și relații |
| `/medicines` | Pozițiile active și condițiile aferente |
| `/rules` | Articolele și regulile generale ale hotărârii |

Listele au contractul `{success, rows, totalCount, source, start, limit}`.
Paginare: `start >= 0`, `limit=1..2000`, implicit 50. `q` caută textual.
Listele de grupe acceptă `code` și `section`. `/programs?selectable=true`
returnează numai codurile numerice P cu medicamente active, inclusiv descendenți.
`prescriptionNumber` este numărul literal de după P (P6.5.2 → 6.5.2), nu un cod
NHP dedus din catalog. P1.A/B/C sunt identificatori compuși din P1 și litera
subprogramului; nu li se inventează numere pentru rețetă.

Filtre medicamente: `code` (ID poziție), `sublist`, `section`, `diseaseCode`,
`programCode`, `atc`, `dci`, `q`. ATC și DCI sunt comparații exacte.
Filtrarea pe program sau grupă include descendenții. Nu există rânduri abrogate
în snapshot; `status=all` are același rezultat ca `active`.

Exemple:

```text
GET /api/siui-data/legislation/hg-720-2008/medicines?diseaseCode=G3
GET /api/siui-data/legislation/hg-720-2008/medicines?diseaseCode=G7
GET /api/siui-data/legislation/hg-720-2008/medicines?programCode=P6.5
GET /api/siui-data/legislation/hg-720-2008/programs?selectable=true
```

Import: `POST .../import`, corp `application/pdf`, maximum 32 MiB.
`?dryRun=true` întoarce documentul extras fără acces la baza de date.
Fără `dryRun`, validarea precedă blocarea/scrierea. O dată de consolidare mai
veche decât cea existentă este respinsă. Un eșec de scriere produce rollback.
Cititorii văd fie snapshotul vechi, fie pe cel nou, niciodată setul intermediar gol.
Pagina `/siui-data-legislation` oferă previzualizare, import și consultare.

## Import și export prin CLI

Operatorul folosește configurația privată existentă a serviciului:

```sh
./wisemed-siui-data --import-law-pdf /cale/hg720.pdf \
  --law-dry-run --law-export-json /cale/hg720.json

./wisemed-siui-data --config deployments/config.yaml \
  --import-law-pdf /cale/hg720.pdf
```

Dry-run nu deschide PostgreSQL. Importul real folosește aceeași tranzacție și
același parser ca API-ul. Nu se modifică importurile CNAS sau protocoalele.

## Integrarea rețetei WiseMED

`Nr PNS` este un autocomplete ACE. Controllerul rețetei cere lista prin
`SiuiDataLegislation` / `SiuiDataClient`, exclusiv server–server; JWT-ul nu ajunge
în browser. Numerele noi/modificate sunt validate din nou în modelul rețetei.
Valorile istorice neschimbate nu sunt reinterpretate la o editare. Erorile API
sunt afișate, fără revenire la o listă locală sau la nomenclatorul CNAS.
Selecția programului nu dovedește înscrierea pacientului în program.

Backendul SIUI-DATA trebuie actualizat și legea importată înainte de folosirea
selectorului; o versiune veche răspunde 404, iar lipsa importului este explicită.
