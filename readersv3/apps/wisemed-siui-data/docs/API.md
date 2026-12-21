# API WiseMED SIUI Data

Prefix: `/api/siui-data/`. Autentificare: sesiune WiseMED, identitate WSM verificată sau Bearer JWT pe HTTPS. Upload, sincronizare, setup și ștergere de versiuni cer administrator. Mutările din browser cer aceeași origine. Personalizările sunt exclusiv în pagina internă; tokenurile per CUI sunt acceptate doar la endpointurile targeted ale propriului CUI. `Cache-Control: no-store`.

## Formatul răspunsurilor

Obiect unic (status, detaliu serviciu/import, configurație, token, pornire upload/sync):

```json
{"success":true,"data":{"importId":"...","status":"queued"}}
```

Liste (inclusiv categorii, nomenclatoare, înregistrări, versiuni, conexiuni bridge):

```json
{"success":true,"totalCount":125,"rows":[{"code":"001","name":"Consultație"}],"limit":50,"start":0}
```

`totalCount` este totalul după aplicarea filtrelor, înaintea paginării. `rows` este întotdeauna un array, inclusiv când este gol. Listele pot avea metadate suplimentare la nivelul rădăcinii: `importId`, `type`, `asOf`, `versions`, `asOfByType`, `nextStart`, `lastCheckedAt`, `connected`. Detaliile sunt întotdeauna în `data`. Acest contract înlocuiește răspunsurile vechi fără envelope și câmpurile `items` / `codes`.

Erori, cu status HTTP corespunzător:

```json
{"success":false,"error":"Error txt"}
```

`HEAD services/{code}` nu are body, conform HTTP; statusul și headerele indică rezultatul.

## Paginare

Toate listele acceptă `limit` (implicit 50, interval 1–1000) și `start` (implicit 0, offset nenegativ):

```http
GET /api/siui-data/simple-services?type=CLIN&limit=50&start=0
GET /api/siui-data/simple-services?type=CLIN&limit=50&start=50
```

`limit=50` returnează cel mult 50 de rânduri. `start >= totalCount` returnează `rows:[]`, păstrând totalul. Ordinea serviciilor este după cod și versiune; înregistrările brute după ordinal și versiune; versiunile după data pornirii descrescător și ID. În `/services`, un serviciu asociat cu mai multe valori cerute apare o singură dată în aceeași categorie. În `/simple-services` și `/simple-drugs`, `totalCount`, `start`, `limit` și `nextStart` se referă la rândurile plate rezultate după expandarea și filtrarea relațiilor.

Compatibilitate: `after` / `nextAfter` rămân disponibile pentru `/services` și înregistrări dintr-un singur tip; `after` nu se combină cu `start > 0` sau cu mai multe tipuri. `simple-services` și endpointurile de medicamente acceptă numai `start`/`limit`, fără `after`. `offset` este respins; utilizați `start`. `totalCount` rămâne totalul filtrat și când se folosește `after`.

## Filtre simple și array-uri

Fiecare filtru de căutare acceptă un string simplu sau mai multe valori. Valorile aceluiași filtru se combină prin **OR**, iar filtrele diferite prin **AND**.

```http
GET /api/siui-data/services?type=CLIN&specialty=CARD
GET /api/siui-data/services?type=CLIN&specialties[]=CARD&specialties[]=DERM&limit=50&start=0
GET /api/siui-data/simple-services?type=CLIN&specialties[]=CARD&specialties[]=DERM&package[]=BAZA&package[]=EXTINS&isExam=true
GET /api/siui-data/records/Drug?type=CLIN&attr.atc[]=G02CX&attr.atc[]=N02BE
GET /api/siui-data/versions?partnerCategory[]=CLIN&partnerCategory[]=PARA&limit=50&start=0
```

Array-uri acceptate: `key[]=A&key[]=B`, `key[0]=A&key[1]=B`, parametri repetați `key=A&key=B`, sau un array JSON de string-uri în valoarea parametrului (`key=["A","B"]`, codificat URL). `specialties` și `specialities` sunt aliasuri pentru `specialty`. Maximum 100 de valori per filtru, 512 octeți per valoare, 32 filtre `attr.*`. Nu se separă implicit valorile prin virgulă.

### Chips cu toate fragmentele obligatorii

Filtrele de text acceptă și sufixul `All`: `nameAll[]=consulta&nameAll[]=repetata` cere **ambele fragmente (AND)**, indiferent de ordine, majuscule sau diacritice. Fără sufix, array-ul păstrează OR. Un string simplu funcționează în ambele variante. Sunt acceptate aceleași forme de array descrise mai sus, inclusiv array JSON. Fragmentele `%` și `_` sunt text literal.

| Endpointuri | Filtre cu variantă `All` |
|---|---|
| `services`, `simple-services`, `targeted_services/{CUI}`, `targeted-simple-services/{CUI}` | `name`, `q`, `specialtyName` |
| `physicians`, `simple-physicians` | `name`, `q`, `specialtyName`, `insuranceHouseName` |
| `drugs`, `simple-drugs`, `drug-compensations`, `drug-relations` | `name`, `q`, `activeSubstance`, `concentration`, `pharmaceuticalForm`, `presentationMode`, `company`, `diseaseName`, `nationalProgramName`, `copaymentListName`, `commissionName`, `diagnosisName` |
| `records/{kind}`, `drug-records/{kind}`, `physician-records/{kind}` | `name`, `q` |

`nameAll` caută toate fragmentele în aceeași denumire. `specialtyNameAll` cere toate fragmentele în **aceeași specialitate**; nu împarte fragmentele între specialități diferite. La medici și medicamente, filtrele de relație se aplică în continuare aceleiași asocieri; diagnosticele cerute trebuie să corespundă aceleiași înregistrări. Filtrele pentru un CUI păstrează obligatoriu restricțiile profilului său.

`qAll` caută toate chip-urile în textul general al elementului; acestea pot corespunde unor câmpuri diferite. La servicii, medicamente și medici, fiecare chip păstrează regula `q`: maximum 8 cuvinte, minimum 2 caractere pe cuvânt, toate cuvintele obligatorii. În înregistrările brute `qAll` caută fragmente în denumire/descriere. Codurile exacte, flag-urile și limitele numerice păstrează filtrele lor existente.

```http
GET /api/siui-data/services?nameAll[]=consultatie&nameAll[]=repetata
GET /api/siui-data/simple-services?specialtyNameAll[]=cardio&specialtyNameAll[]=logie
GET /api/siui-data/physicians?nameAll[]=popescu&nameAll[]=stefan
GET /api/siui-data/records/Speciality?qAll[]=cardio&qAll[]=logie
GET /api/siui-data/simple-drugs?type=CLIN&presentationModeAll[]=cutie&presentationModeAll[]=20&activeSubstanceAll[]=paracet&activeSubstanceAll[]=molum
```

În Exploratorul API selectează parametrul cu sufix `All`, apoi introdu chip-urile ca array JSON: `["cutie", "20"]`. Explicația afișează AND, iar URL-ul final conține valorile `[]`.

Filtre servicii complete și simplificate:

- `type` / `partnerCategory`: CLIN (implicit), PARA, PHM sau array cu mai multe categorii; fiecare tip cerut trebuie să aibă date importate.
- `code`: cod exact sau mai multe coduri; `name` / `nameAll`: fragmente de denumire.
- `q`: căutare fără diferențe de majuscule/diacritice în cod, denumire, grupă și specialități. Un string poate conține până la 8 cuvinte de minimum 2 caractere; toate cuvintele din acel string sunt obligatorii. Un array oferă expresii alternative.
- `specialty`: coduri exacte; `specialtyName`: fragmente de denumire normalizate.
- `group`, `package`, `serviceType`: valori exacte.
- `isExam`, `opRoom`, `isConnectedService`, `highLevel`, `recByPC`, `formula`, `inClinic`: true/false, inclusiv array-uri. Sunt recunoscute și valorile XML 1/0.
- `attr.{nume}`: egalitate pe atributele originale; numele și valorile sunt parametrizate SQL.

`records/{kind}` acceptă `type`, `code`, `name`, `nameAll`, `q`, `qAll`, `attr.*`, flag-uri și paginare. `includeInactive` nu este acceptat. Sunt disponibile numai înregistrările valabile la import, fără câmpuri de valabilitate, cu excepția `PhysicianSpeciality`. `catalogues` acceptă `type`, `kind` și paginare. `categories` acceptă `code` / `partnerCategory`, `name`, `group`, `supported` și paginare.

Parametrii de control (`limit`, `start`, `after`), identificatorii din cale și selectoarele unei operații de scriere cer o singură valoare. Array-urile nu lansează importuri sau ștergeri în masă.

## Endpointuri

| Metodă / rută | Rezultat |
|---|---|
| `GET categories` | Listă: cele 14 categorii, nume, grup, `supported` |
| `GET status` | Obiect: versiunile active și metricile procesului |
| `GET services` | Listă: servicii cu toate atributele și relațiile |
| `GET simple-services` | Listă: servicii simplificate, aceleași filtre și paginare |
| `GET/HEAD services/{code}?type=CLIN` | Obiect: un serviciu dintr-un singur tip |
| `GET catalogues` | Listă: tipuri de înregistrări, total și active |
| `GET records/{kind}` | Listă: înregistrări brute, atribute și eventual copii XML |
| `GET versions` | Listă: istoric importuri și `lastCheckedAt` per categorie |
| `GET imports/{id}` | Obiect: progres și rezultat import |
| `DELETE imports/{id}` | Obiect: elimină doar versiuni inactive și finalizate |
| `POST /upload` | Obiect, HTTP 202: upload ZIP direct pe HTTPS |
| `POST upload` / `POST import` | Aliasuri de upload ZIP sub prefixul API |
| `GET/PUT settings` | Obiect: PostgreSQL, director local și limite; parola nu este returnată |
| `GET bridge/connections` | Listă: bridge-uri SIUI și metadată `connected` |
| `POST bridge/sync` | Obiect, HTTP 202: download prin WSM și import dacă sursa e mai nouă |
| `POST auth/token` | Obiect: `access_token`, `token_type`, `expires_in` (900 secunde) |
| `GET debug` | Obiect: HTML-ul exploratorului, pentru consola WSM |

Categoriile neimplementate au istoric gol și nu acceptă upload/sync. CLIN, PARA și PHM au date independente. Nomenclatoarele brute comune nu sunt suprascrise între categorii.

## Servicii simplificate

`GET /api/siui-data/simple-services` returnează câte un obiect plat pentru fiecare combinație serviciu × pachet × specialitate. De exemplu, 2 pachete și 3 specialități produc 6 rânduri pentru același serviciu.

```json
{
  "code":"001",
  "kind":"ClinicService",
  "name":"Consultație",
  "type":"CLIN",
  "isExam":true,
  "opRoom":false,
  "isConnectedService":true,
  "group_code":"G1",
  "package_code":"BAZA",
  "package_name":"Pachet de bază",
  "package_points":"12.3500",
  "package_value_lei":"42.00",
  "package_points_srg":"7.5",
  "speciality_code":"CARD",
  "speciality_name":"Cardiologie"
}
```

Nu există array-uri sau obiecte imbricate în rânduri. Filtrele `package`, `specialty`/`specialties`/`specialities` și `specialtyName` restrâng combinațiile returnate. Ordinea este cod serviciu, versiune, cod pachet, cod specialitate și pozițiile asocierilor din sursă. Paginarea se aplică după expandare; același serviciu poate ocupa mai multe pagini. Dacă lipsesc pachetele ori specialitățile, serviciul rămâne prezent cu câmpurile relației lipsă `null`. PARA are `kind=LaboratoriesService`, cu specialități `null`. Punctajele și sumele păstrează string-urile XML; flag-urile lipsă sunt `false`. `/services` păstrează graful complet.

Fiecare pagină de servicii/înregistrări și calculul totalului folosesc același snapshot PostgreSQL. `versions` / `asOfByType` identifică versiunile pentru fiecare tip; la un singur tip sunt furnizate și `importId`, `asOf`, plus headerele `X-Catalogue-Version` și `X-Catalogue-As-Of`. Dacă un import schimbă versiunea între pagini, comparați metadatele și reluați paginarea pentru o listă coerentă.

## Upload și WSM

```sh
curl --fail --cacert ca.pem -H "Authorization: Bearer $SIUI_ADMIN_JWT" \
  -F type=CLIN -F file=@NomenclatoareClinice_20261001.xml.zip \
  https://localhost:19114/upload
```

Alternativ `POST /upload?type=PARA`, `Content-Type: application/zip`, corpul ZIP. `X-Catalogue-Filename` transmite numele sursei. Succesul HTTP 202 înseamnă acceptare; urmăriți `data.importId` prin `GET imports/{id}` până la `data.status=ready` sau `failed`. Limite implicite: 4096 MiB ZIP, 16384 MiB XML, 120 minute. Importul nu întrerupe accesul la datele active.

Sincronizare: `POST bridge/sync` cu body `{"partnerCategory":"CLIN","connection_id":"..."}`. Cu un singur bridge, `connection_id` poate lipsi. Necesită WSM conectat, `connections:read`, `route:command`, `api:invoke` și un bridge configurat CNAS. `start` pentru CNAS este ora pornirii ultimei verificări WSM reușite pe categorie (`ready` sau `unchanged`), altfel 1 ianuarie din anul precedent în UTC. Erorile nu avansează reperul. CNAS poate returna ultima versiune disponibilă; numai data fișierului primit decide activarea. O dată egală/mai veche produce `unchanged`, fără reimport.

`GET versions` expune `lastCheckedAt` pe întreg istoricul, independent de pagină. Stări: `queued`, `downloading`, `parsing`, `ready`, `failed`, `unchanged`; `state`: `running`, `success`, `fail`. Statisticile au `total` și `active` pe tip de înregistrare; ambele reprezintă rândurile valabile păstrate la import.

JSON poate fi apelat și prin WSM `api.request`, cu același contract și aceleași drepturi. Limita comună este 4 MiB per mesaj, iar downloadul din bridge se transferă în bucăți. Uploadurile mari cer HTTPS direct. Limita fișierului CNAS comprimat în bridge este 64 MiB. Nu se retrimite automat o operație CNAS după eroare.

## Debug

În meniul Debug și la `/siui-data-debug`: alegerea fiecărui endpoint, query-uri simple/array, `start`/`limit`, URL final complet cu valorile codificate, copiere URL, body JSON sau fișier ZIP și răspuns JSON indentat, status HTTP și durată. Nicio operație nu este lansată la simpla selectare a endpointului; cererile se trimit numai cu „Execută cererea”. Drepturile sunt verificate de endpoint. Tokenurile generate sunt afișate doar în rezultatul cererii și nu sunt salvate de explorator.


## Medicamente simplificate

`GET /api/siui-data/simple-drugs` păstrează atributele simple ale medicamentului (`code`, `kind`, `type`, `name`, `activeSubstance`, `concentration`, `pharmaceuticalForm`, `presentationMode`, `company`, `country`, `atc`, flag-uri, `qtyPerPackage`, `pricePerPackage`, `prescriptionMode`). Fiecare asociere CNAS devine un rând plat, combinat cu fiecare diagnostic DCI asociat. Listele de relații sunt reunite prin rânduri identificate prin `sourceKind`: `CopaymentListDrug`, `CopaymentListActiveSubst`, `CopaymentListProtocolTherapeutic`, `NHP_DRUG`. Lista, programul, boala, aprobarea și prețurile de pe un rând provin din aceeași asociere CNAS.

Câmpuri suplimentare, toate scalare sau `null`:

| Câmpuri | Conținut |
| --- | --- |
| `active_substance_name`, `concentration_name`, `pharmaceutical_form_name`, `country_name`, `atc_name` | Denumirile definițiilor asociate |
| `copayment_list_code`, `copayment_list_name`, `copayment_list_percent` | Lista de compensare |
| `national_program_code`, `national_program_name` | Programul național al asocierii |
| `disease_code`, `disease_name` | Categoria bolii din asociere |
| `approval_code`, `approval_name` | Aprobarea/comisia |
| `maxPrice`, `referencePrice`, `maxPriceUT` | Prețurile din asociere, ca string-uri XML |
| `protocol_code`, `protocol_name` | Protocolul terapeutic |
| `relation_diagnosis_code`, `relation_diagnosis_name` | Diagnosticul restricției CNAS |
| `diagnosis_code`, `diagnosis_name`, `diagnosis_disease_code`, `diagnosis_disease_name` | Diagnosticul asociat DCI și categoria sa |
| `relation_<atributXML>` | Toate atributele originale ale asocierii, inclusiv flag-uri, cantități și perioade |

Exemplu de câmpuri dintr-un rând: `{"code":"D1","name":"Paracetamol","sourceKind":"CopaymentListDrug","copayment_list_code":"A","copayment_list_name":"Lista A","national_program_code":"P1","disease_code":"G1","approval_code":"P","maxPrice":"10.0000","referencePrice":"2.000001","diagnosis_code":"994"}`.

Cinci asocieri CNAS și două diagnostice produc zece rânduri. Fără asocieri sau diagnostice, medicamentul rămâne prezent cu câmpurile lipsă `null`. Filtrele de relație și diagnostic restrâng rândurile returnate; celelalte filtre restrâng medicamentele. Ordinea este cod medicament, versiune, ordinal asociere și poziție diagnostic. `totalCount` și paginarea se calculează după expandare și filtrare. Nu este necesar reimportul pentru schimbarea formatului unui import care are deja proiecția de medicamente. `/drugs` și `/drugs/{code}` păstrează documentele complete.

## Medicamente: import și relații

Importul CLIN/PARA construiește și medicamentele prezente în sursă. PHM este acum implementat pentru nomenclatoarele Farmacii, prin upload, WSM și director local (`NomenclatoareFarmacii_YYYYMMDD.xml`). PHM necesită containerul `Drugs`, fără să pretindă că are servicii clinice. Aceleași limite și maximum două importuri simultane per proces se aplică; blocarea PostgreSQL este independentă pe cele trei categorii.

Schema PostgreSQL se migrează la versiunea 2, fără ștergerea importurilor. Versiunile existente păstrează serviciile accesibile; **trebuie reimportate o dată** pentru proiecția de medicamente. `drugProjectionReady=false` indică această situație, iar endpointurile de medicamente răspund 503 cu instrucțiunea de reimport. Nu se interpretează lipsa proiecției ca un catalog gol. Pentru prima reconstrucție folosiți upload manual; watcherul/WSM continuă să evite reimportarea automată a aceleiași date.

La import sunt preasamblate medicamentele active și relațiile active la `asOf`, în aceeași tranzacție cu serviciile și activarea versiunii. Datele expirate și viitoare sunt excluse înainte de scriere. Câmpurile validFrom/validTo nu sunt stocate în nomenclatoarele de medicamente. Medicamentele sau definițiile active duplicate, referințele fundamentale lipsă și ciclurile ATC resping importul; versiunea anterioară rămâne accesibilă. Lipsa unei definiții opționale pe o relație păstrează codul original în atribute și îl marchează în `unresolvedReferences`.

Relații verificate pe XSD și arhivele CNAS furnizate:

| Origine | Legătură / reprezentare |
|---|---|
| `Drug.activeSubstance` | `ActiveSubstance.code`; în sursa reală, codul este chiar denumirea DCI |
| `Drug.concentration` | `Concentration.concentration`; această definiție nu are atribut `code` |
| `Drug.pharmaceuticalForm` | `PharmaceuticalForm.code` |
| `Drug.country` | `Country.code` |
| `Drug.atc` | `ATC.code`, apoi `ATC.parentATC`; documentul conține `atcHierarchy` |
| `Drug.presentationMode`, `company`, `prescriptionMode` | Texte/coduri originale; nu inventăm dicționare pentru ambalaje, producători sau echivalențe cu `PrescriptionType` |
| `CopaymentListDrug.drug` | `Drug.code`; fiecare asociere are propriile prețuri, program, boală și aprobare |
| `copaymentListType` | `CopaymentListType.code`, inclusiv procentul de bază și regulile `CpmetLstTypePersState → PersonState` în `personStateRules` |
| `nhpCode` / `NHP_DRUG.nhp` | `NHP.code`, cu descriere, `programCode` și celelalte atribute |
| `CopaymentListDrug.diseaseCode` | `DiseaseCategory.code` (de exemplu G15), **distinct de ICD10** |
| `hgIcd10`, `CopaymentListProtocolTherapeutic.icd10` | `ICD10.code` |
| `ActSubstICD10` | DCI → ICD10 → DiseaseCategory, expus separat în `diagnoses` |
| `CopaymentListActiveSubst` | DCI + `aTC` → medicamente cu aceeași DCI și același ATC; păstrează `diseasecategory`, lista, programul și aprobarea |
| `CopaymentListProtocolTherapeutic` | DCI + `atc` → medicamentele corespunzătoare; păstrează protocolul, lista, boala, diagnosticul și programul |
| `NHP_DRUG` | `type=DRG`: cod de medicament; `type=ACS`: cod de substanță activă. Păstrează `NHP_DRUG_TYPE` și programul. Bunurile/serviciile din celelalte tipuri nu sunt transformate în medicamente |

`TherapeuticalSchema`, `MedicalFormType`, `NHPCategory` și celelalte nomenclatoare conexe sunt accesibile prin endpointurile brute filtrate pe atribute. Nu inferăm indicații terapeutice numai pentru că două înregistrări au același program național.

### Endpointuri medicamente

| Rută | Rezultat |
|---|---|
| `GET drugs` | Medicamente unice, cu definiții și graful complet de relații |
| `GET simple-drugs` | Rânduri plate: medicament × asociere CNAS × diagnostic DCI, fără obiecte/array-uri imbricate |
| `GET/HEAD drugs/{code}?type=CLIN` | Un medicament, dintr-o singură categorie |
| `GET drug-compensations` | Asocierile `CopaymentListDrug` filtrate, fiecare cu prețurile și definițiile sale |
| `GET drug-relations` | Toate cele patru tipuri de relații; `sourceKind` distinge regulile pe medicament, DCI, protocol și NHP |
| `GET drug-catalogues` | Tipurile de înregistrări relevante pentru medicamente, număr total și active |
| `GET drug-records/{kind}` | Alias restrâns la nomenclatoare medicamentoase al `records/{kind}` |

Toate folosesc același format `success/data` sau `success/totalCount/rows`, autentificarea existentă și paginarea `limit`/`start`. Pentru medicamente nu se acceptă `after` sau `offset`. Selectarea implicită este CLIN; pentru sursa Farmacii folosiți `type=PHM`. `status` și istoricul importului expun `drugs` și `drugProjectionReady`.

Documentul complet conține `attributes`, definițiile `activeSubstance`, `concentration`, `pharmaceuticalForm`, `country`, `atc`, `atcHierarchy`, și array-urile `compensations`, `substanceCompensations`, `therapeuticProtocols`, `nationalProgramDrugs`, `diagnoses`. Fiecare relație păstrează `sourceKind`, atributele originale și definițiile asociate. Datele monetare și cantitățile sunt string-uri cu precizia XML; comparațiile de preț folosesc PostgreSQL `numeric`, fără rotunjiri float.

### Filtre medicamente

String simplu sau array; OR între valorile aceluiași filtru, AND între filtre. Pentru toate fragmentele în același câmp folosește varianta `All` din tabelul de mai sus (inclusiv aliasurile `drugAll`, `medicineAll`, `substanceAll`, `formAll`, `packagingAll`):

- `code` / `drugCode`: cod exact; `name` / `drug` / `medicine`: fragment de denumire; `q`: căutare pe cod, denumire, DCI, concentrație, formă, prezentare și producător.
- `activeSubstance` / `substance`, `concentration`, `pharmaceuticalForm` / `form`, `presentationMode` / `packaging`, `company`: fragmente normalizate. Pentru egalitate exactă: `activeSubstanceCode`, `concentrationCode`, `pharmaceuticalFormCode`.
- `country`, `atc`, `prescriptionMode`: coduri exacte; `atcPrefix`: prefix ATC.
- `isSpecial`, `isFractional`, `isBrand`, `hasBioEchiv`: boolean sau array de booleeni. `isNarcotic` păstrează clasificarea originală ca string, nu o transformă arbitrar în boolean.
- `copaymentListType` / `copaymentList`, `nhpCode` / `nationalProgram`, `diseaseCode`: coduri exacte. `copaymentListName`, `nationalProgramName`, `diseaseName`: fragmente din denumiri.
- `needApproval` / `commission`: codul aprobării, inclusiv 0, M, P, S, N, J, A; `commissionName`: fragment de denumire. Codurile necunoscute rămân păstrate. Nu există un nomenclator separat de comisii în aceste surse.
- `maxPrice`, `referencePrice`, `maxPriceUT`, `pricePerPackage`: egalitate numerică sau array de valori alternative. Fiecare acceptă sufixele `Min` și `Max` pentru interval **inclusiv**, de exemplu `referencePriceMin=1.25&referencePriceMax=5`. Limitele sunt scalare, nenegative, cu separator punct; minimul nu poate depăși maximul. Un preț absent nu este tratat ca zero.
- `specialLaw`, `needSpecialty`, `overValue`, `openCircuit`: flag-uri ale relației, true/false; `contractCv`, `hgIcd10`, `classifInsulin`: valori exacte.
- `diagnosisCode`, `diagnosisName`: diagnosticul legat explicit de DCI prin `ActSubstICD10`. Pentru diagnosticul dintr-o compensare utilizați `hgIcd10` / `diseaseName`.
- `sourceKind`: CopaymentListDrug, CopaymentListActiveSubst, CopaymentListProtocolTherapeutic, NHP_DRUG.
- `attr.*`: atribut original al medicamentului; `compensation.attr.*`: atribut original al relației. Maximum 32 de filtre de atribute în total. Parametrii necunoscuți ai căutării de medicamente sunt respinși cu 400 pentru a evita ignorarea accidentală a unui filtru.

**Filtrele listei, programului, bolii, aprobării și prețurilor se aplică pe aceeași relație.** Nu se combină prețul din lista A cu programul din lista C1. O căutare în `drugs` selectează medicamentele potrivite, dar returnează întregul lor graf; pentru numai asocierile potrivite utilizați `drug-compensations` sau `drug-relations`. `totalCount` numără medicamente la `/drugs`, relații la endpointurile de relații și combinații plate la `/simple-drugs`.

```http
GET /api/siui-data/drugs?type=CLIN&name=paracetamol&limit=50&start=0
GET /api/siui-data/simple-drugs?type=PHM&activeSubstance[]=PARACETAMOLUM&activeSubstance[]=IBUPROFENUM&isSpecial=false
GET /api/siui-data/drugs?type=CLIN&copaymentListType=C1&diseaseCode=G15&needApproval=P&maxPriceMin=10&maxPriceMax=100
GET /api/siui-data/drug-compensations?type=PHM&nhpCode=3&referencePriceMin=1&referencePriceMax=20
GET /api/siui-data/drug-relations?type=PHM&sourceKind=NHP_DRUG&limit=50&start=0
GET /api/siui-data/drug-records/Concentration?type=PHM&code=500%20mg
```

Exploratorul API oferă pentru fiecare endpoint un **combobox cu parametrii acceptați** și explicația discretă sub parametrul selectat. La alegerea `attr.*` / `compensation.attr.*` apare câmpul pentru numele atributului original. Explicațiile indică array-urile, intervalele și semnificația codurilor; URL-ul final reflectă fiecare modificare.


## Medici: getPhysicianCatalogues

Arhiva se importă prin `POST /upload` (sau `/api/siui-data/upload`) cu `type=PHYS` și conține ambele fișiere `MediciCNAS_YYYYMMDD.xml` și `MediciOPSNAJ_YYYYMMDD.xml`. PHYS este un tip intern de set de date, separat de categoriile de furnizori CNAS. Importul este atomic: ambele surse se validează înainte de activare, iar versiunea anterioară rămâne accesibilă. Un ZIP incomplet eșuează fără înlocuirea datelor active.

Fișierele au dicționare proprii `Speciality`, `InsuranceHouse`, `InsuranceHouseType`; legătura este `Physician.stencil` → `PhysicianSpeciality.stencil`, apoi `specialityCode` → `Speciality.code`, `insuranceHouse` → `InsuranceHouse.code`, `InsuranceHouse.type` → `InsuranceHouseType.code`. Identitatea unui medic este `(source, stencil)`, unde `source` este `CNAS` sau `OPSNAJ`. O parafă poate exista în ambele surse. Numele și contractele se păstrează pentru fiecare sursă, fără amestecarea definițiilor.

| Endpoint, cu prefixul `/api/siui-data/` | Rezultat |
| --- | --- |
| `GET physicians` | Un rând per medic și sursă; `attributes` și `specialities` cu asocierile complete |
| `GET physicians/{stencil}?source=CNAS` | Un medic; dacă parafa este ambiguă și sursa lipsește, HTTP 409 |
| `HEAD physicians/{stencil}?source=CNAS` | Verificare existență fără body |
| `GET simple-physicians` | Rânduri plate per medic × asociere activă specialitate–contract |
| `GET physician-catalogues` | Nomenclatoarele și statisticile din export |
| `GET physician-records/{kind}` | Înregistrări curente, inclusiv `source`, fără câmpuri de valabilitate, cu excepția `PhysicianSpeciality` |

Tipul implicit pentru aceste endpointuri este PHYS. Listele folosesc `success`, `totalCount`, `rows`, `limit`, `start`, `nextStart`; nu acceptă `after` la căutarea medicilor. `physicians` numără medicii pe sursă; `simple-physicians` numără asocierile filtrate. Fără asocieri active, medicul rămâne în lista simplificată cu câmpuri ale relației `null`. Datele active se determină din perioadele XML la data importului; înregistrările istorice și viitoare nu se stochează. Înregistrările `PhysicianSpeciality` fără un medic activ corespunzător rămân în datele brute și în statistici; nu se inventează medici pentru acestea.

Filtrele acceptă string sau array, OR în cadrul câmpului și AND între câmpuri:

| Filtru | Semnificație |
| --- | --- |
| `source` | `CNAS` / `OPSNAJ` |
| `name` | Fragment din nume, fără diferențe de majuscule sau diacritice |
| `stencil` (aliasuri `code`, `parafa`) | Parafa exactă |
| `q` | Cuvinte în nume și parafă |
| `specialty`, `specialties`, `specialities`, `specialityCode` | Coduri exacte de specialitate |
| `specialtyName`, `specialityName` | Fragment din denumirea specialității |
| `contractType` | Cod exact SIUI: CLN, SPT, CMG, STM, PAR, PNS etc. |
| `contractNo` | Număr exact de contract |
| `physicianType` | Cod exact SIUI: A, H, F, P, S |
| `insuranceHouse`, `insuranceHouseName`, `insuranceHouseType` | Cod, fragment din numele casei și tipul casei |
| `attr.<nume>` | Atribut original al medicului |
| `association.attr.<nume>` | Atribut original al asocierii medic–specialitate–contract |

Filtrele specialității, contractului și casei se verifică pe **aceeași asociere**. `/physicians` returnează toate asocierile active ale medicului selectat; `/simple-physicians` returnează numai rândurile potrivite.

```http
GET /api/siui-data/physicians?name=popescu&limit=50&start=0
GET /api/siui-data/physicians?stencil[]=A72003&stencil[]=D85112
GET /api/siui-data/simple-physicians?source=CNAS&specialties[]=CARDIOLOGIE&specialties[]=MEDICINA%20INTERNA&contractType[]=CLN&contractType[]=SPT&limit=50&start=0
GET /api/siui-data/physicians/A72003?source=CNAS
GET /api/siui-data/physician-records/PhysicianSpeciality?source=OPSNAJ
```

Rândul simplificat conține numai valori scalare sau `null`:

```json
{
  "code":"P1", "stencil":"P1", "name":"Ștefan Popescu",
  "kind":"Physician", "type":"PHYS", "source":"CNAS",
  "speciality_code":"CARD", "speciality_name":"Cardiologie",
  "contractNo":"100", "contractType":"CLN", "physicianType":"A",
  "insurance_house_code":"CAS-BV", "insurance_house_name":"CAS Brașov",
  "insurance_house_type_code":"CJAS", "insurance_house_type_name":"Casă județeană"
}
```

În plus, `association_<atributXML>` păstrează toate atributele originale ale asocierii. Dicționarele lipsă produc denumiri `null`, păstrând codul din asociere.

Directorul local selectează separat cele mai noi componente CNAS și OPSNAJ din `local_import_dir` și subdirectorul `getPhysicianCatalogues`. Exportul general `Medici_YYYYMMDD.xml` poate furniza componenta CNAS. Ambele fișiere trebuie să fie stabile; publicarea este atomică și nicio componentă nu poate regresa față de versiunea activă. Datele reale `issueDate` se păstrează separat în `sourceDates`, afișate în Versiuni. Importul curent folosește `Medici_20261201.xml` (CNAS 2026-12-01) și `MediciOPSNAJ_20261021.xml` (OPSNAJ 2026-10-08), conform selecției acceptate.

WSM: `POST bridge/sync` cu `{"partnerCategory":"PHYS","connection_id":"..."}` apelează bridge-ul `general/getPhysicianCatalogues` cu `parameters:{}` și transferă ZIP-ul în bucăți. Operația SIUI nu primește `start` sau `partnerCategory`. Datele `issueDate` se compară separat pentru CNAS și OPSNAJ: se importă dacă măcar una avansează; dacă ambele sunt egale, rezultatul este `unchanged`. O sursă mai veche decât versiunea activă produce eșec pentru a preveni regresia celeilalte surse. Data maximă este afișată ca data generală a exportului. Dashboardul include PHYS, numărul de medici și acțiunea de import/sincronizare. Exploratorul API oferă endpointurile, filtrele, explicațiile și URL-ul final.

Numărătorile curente se citesc din metadatele importului și din raportul de reconciliere. Asocierile valabile din sursă fără medic corespunzător rămân accesibile în datele brute; nu generează medici sau relații proiectate fictive. Perioadele inversate sunt excluse la import.


## Personalizări interne și servicii țintite

### Interfața confidențială

`/siui-data-clients` este o pagină HTTP locală, accesibilă numai administratorului autentificat prin sesiunea WiseMED. Importul, istoricul, portofoliul, contractele, medicii și administrarea cheilor folosesc rute auxiliare sub aceeași pagină, **în afara `/api/`**. Aceste rute resping orice Bearer JWT (inclusiv global), identitatea WSM și utilizatorii fără rol de administrator. Mutările cer HTTPS și header intern de protecție CSRF; nicio rută nu permite CORS. Răspunsurile sunt `no-store`. Rutele private nu apar în Exploratorul API.

Pagina importă un XML sau un ZIP cu personalizări din aceeași categorie, maximum 64 MiB la upload și 128 MiB XML expandat. Categoria se selectează în interfață; pentru nume precum `PARA.xml` se selectează automat. Sunt acceptate cele 14 categorii de furnizori, fără PHYS. CUI-ul se citește din `provider.uic`, nu se introduce separat; prefixul RO și zerourile inițiale sunt normalizate. Un ZIP cu mai multe personalizări se publică într-o singură tranzacție: un document invalid anulează întregul import. Datele vechi rămân disponibile.

Datele păstrate sunt atributele furnizorului, contractele/convențiile, personalul și specialitățile acestuia. Listele de pacienți și celelalte secțiuni fără legătură cu profilul de contracte nu sunt reținute. Documentele confidențiale sunt în tabele `siui_client_*`, fără amestec cu `siui_data_records` sau istoricul public al nomenclatoarelor.

### Istoric și eligibilitate

Identitatea unei versiuni este `(CUI, categorie importată, cod furnizor, issueDate)`. `issueDate` devine momentul de aplicare; o valoare fără fus orar se interpretează în Europe/Bucharest. Reimportul aceluiași document este idempotent. Alt conținut la exact același issueDate este respins, pentru a nu modifica retroactiv o versiune; se importă o personalizare cu issueDate nou.

La o dată aleasă se selectează ultima versiune cu issueDate până la sfârșitul zilei respective, separat pe categorie și cod furnizor. Versiunile mai noi nu modifică profilul anterior. În lipsa unei versiuni aplicabile, profilul este gol. Valabilitățile `validFrom`/`validTo` sunt inclusive; perioadele inversate sau invalide sunt respinse. Personalizarea care elimină un medic/specialitate îl elimină din profil de la noul issueDate. Nu există editare manuală a eligibilității.

Pentru servicii CLIN este necesar, în aceeași personalizare:

1. Un contract cu `categoryCode=CLIN` (alias CLN), activ la data cerută. O convenție nu este contract de servicii.
2. Un medic din lista de personal, cu parafă nenulă și perioadă de activitate care include data.
3. O specialitate a acelui medic, valabilă la aceeași dată.

Categoria importată nu înlocuiește verificarea contractului: SPT poate conține și un contract CLIN. Specialitățile eligibile se reunesc din toate versiunile aplicabile care au contract CLIN activ. Contractul PARA/PAR este importat, afișat și disponibil pentru filtrarea internă a portofoliului, dar nu acordă acces la servicii CLIN.

Pagina arată toate contractele/convențiile din versiunea aplicabilă, cu stare activ/inactiv la data cerută, pe fiecare categorie/furnizor. Portofoliul se poate filtra după CUI/nume și categoria unui contract activ la o dată. Istoricul afișează ultimele 100 de versiuni ale CUI-ului.

### Endpointuri publice țintite

```http
GET /api/siui-data/targeted_services/7991962?atDate=2026-10-22&limit=50&start=0
GET /api/siui-data/targeted-simple-services/7991962?atDate=2026-10-22&limit=50&start=0
```

`targeted_services` întoarce servicii complete, iar `targeted-simple-services` păstrează forma plată serviciu × pachet × specialitate. Ambele folosesc envelope-ul `success/totalCount/rows` și paginarea `limit/start/nextStart`, fără `after`.

`atDate` este scalar, YYYY-MM-DD, implicit data curentă în Europe/Bucharest (`date` este alias; nu se combină cu `atDate`). Profilul este evaluat la această dată. Definițiile serviciilor provin din **nomenclatorul CLIN activ**, identificat prin metadatele `importId`, `asOf`, `versions`; endpointul nu reconstruiește un nomenclator istoric. Data cerută filtrează profilul privat al clientului; nomenclatorul public conține exclusiv snapshot-ul curent.

Filtre acceptate, aceleași string/array ca în `services`: `code`, `q`, `kind`, `specialty`/`specialties`/`specialities`, `specialtyName`, `group`, `package`, `isExam`, `opRoom`, `isConnectedService`, `attr.*`, `limit`, `start`. `type`/`partnerCategory`, dacă sunt furnizate, pot fi numai CLIN. Alte filtre de control sunt respinse. Filtrele utilizatorului se intersectează cu eligibilitatea; nu o pot lărgi, nici prin array-uri. Serviciile complete păstrează numai specialitățile eligibile în graful returnat; lista simplificată întoarce numai combinațiile eligibile. Totalul se calculează după toate restricțiile, în același snapshot PostgreSQL ca profilul și pagina de servicii.

Fără profil, fără contract activ ori fără medici eligibili: HTTP 200, `totalCount:0`, `rows:[]`, inclusiv înainte de primul import al nomenclatorului CLIN. Nu există fallback la lista completă. Răspunsul nu divulgă nume de client/medic, parafe, contracte, personalizări sau ID-uri de profil. CUI-ul din path nu poate fi înlocuit prin query.

### Chei JWT pe CUI

Configurație în `modules.siui-data`:

```yaml
jwt_secret_env: WISEMED_SIUI_DATA_JWT_SECRET # global, numai pe server
client_jwt_secrets: {} # populat din pagina internă, sau map CUI -> secret distinct
```

Fiecare secret are 32–4096 bytes, diferă de cheia globală și de cheile celorlalte CUI-uri. Cheile din map sunt CUI-uri numerice canonice. Nu se expun în GET settings, în istoricul API, în browser sau în răspunsul la salvare. În pagina internă, cheia nouă poate fi copiată înainte de salvare; după salvare se poate numai înlocui/revoca. Rotirea sau ștergerea cheii invalidează imediat tokenurile semnate anterior.

Un JWT al clientului folosește HS256 și exact acest domeniu de acces (timestampurile exemplului se înlocuiesc cu timpul curent):

```json
{"alg":"HS256","typ":"JWT","kid":"7991962"}
```

```json
{
  "iss":"wisemed-siui-data",
  "aud":"siui-data-api",
  "sub":"integrare-client",
  "cui":"7991962",
  "admin":false,
  "iat":1700000000,
  "exp":1700000900
}
```

Headerul `kid` selectează o singură cheie, iar claimul `cui` trebuie să corespundă exact. Un token cu o cheie CUI nu poate pretinde `admin:true`, alt CUI sau cheia globală. Tokenurile lipsă, expirate, modificate, cu alt algoritm ori semnate cu cheia altui CUI sunt respinse cu 401. Un token valid CUI care solicită alt CUI sau alte endpointuri este respins cu 403, chiar dacă în aceeași cerere există o sesiune/identitate administrativă.

Tokenurile CUI pot apela exclusiv GET/HEAD pe cele două endpointuri targeted pentru CUI-ul propriu. Nu pot accesa `/services` fără filtrare, medicamente, medici, configurări, importuri sau emite tokenuri. Cheia globală rămâne pe server; browserul intern de administrator poate emite un token global temporar, valabil pentru mai multe CUI-uri, prin `POST auth/token` cu `{}`. Prin `{"cui":"7991962"}` emite un token cu cheia acelui CUI. Emiterea se permite exclusiv din sesiunea locală de administrator, pe HTTPS; WSM sau alte JWT-uri nu pot emite tokenuri. Tokenurile globale vechi fără `kid` rămân validate cu cheia globală; pentru targeted au nevoie de `admin:true`.

Exemplu de apel al clientului:

```sh
curl --fail --cacert ca.pem \
  -H "Authorization: Bearer $CLIENT_JWT" \
  'https://localhost:19114/api/siui-data/targeted-simple-services/7991962?atDate=2026-10-22&limit=50&start=0'
```

Validare pe exemplele furnizate: CLIN (1 contract și 1 convenție, 27 angajați), PARA (1 contract, 4 angajați), SPT (2 contracte, inclusiv CLIN, și 1 convenție, 13 angajați), AMB (1 convenție, fără angajați), SICK (1 convenție, 32 angajați). La data personalizărilor, profilul reunește 12 specialități eligibile CLIN. Validarea a rulat într-o bază PostgreSQL temporară izolată.


Medicamentele din nomenclatoarele clinice sunt importate împreună cu serviciile: `drugs?type=CLIN` și `simple-drugs?type=CLIN`. Nu este necesară o versiune PHM pentru a le interoga. Dashboardul afișează și numărul medicamentelor active în cardurile CLIN/PARA; `simple-drugs` din Explorator API pornește cu sursa CLIN, fără filtrul implicit `isSpecial=true`. Sursa PHM rămâne selectabilă explicit. Prefixul local `NomenclatoarePHM_YYYYMMDD.xml` este acceptat ca alias al `NomenclatoareFarmacii_YYYYMMDD.xml`.

Validarea strictă a înregistrărilor `Physician`/`PhysicianSpeciality` se aplică numai exportului PHYS (`getPhysicianCatalogues`). În CLIN/PHM, înregistrările auxiliare incomplete ale medicilor se păstrează în sursă fără să blocheze importul medicamentelor.


## CIM10: diagnostice și ierarhie

`GET /api/siui-data/cim10` returnează o listă de obiecte simple `{code, name}`. `GET /api/siui-data/cim10/tree` returnează potrivirile și toți strămoșii lor într-un arbore de obiecte `{code, name, children}`. Frații și celelalte ramuri care nu corespund căutării nu sunt adăugate. Un strămoș necesar apare chiar dacă nu satisface filtrul de nume sau indicatori.

`code` păstrează **identificatorul complet SIUI**, de exemplu `5_111_F45.1`, nu doar `F45.1`. Pentru navigare, trimite codul primit ca `parentCode` și vei primi numai copiii direcți; pentru rădăcini folosește `roots=true`.

La import, proiecția PostgreSQL `siui_data_cim10` păstrează separat denumirea curățată, indicatorii nullable, valorile lor originale, `entityLevel`, părintele și calea până la nod. Denumirea originală rămâne disponibilă intern în `raw_name`, iar arhiva și înregistrările brute nu sunt rescrise. Sufixul cu șase indicatori este extras din dreapta, păstrând virgulele care fac parte din denumire. Ghilimelele reziduale de la granița denumire–indicatori sunt eliminate din denumirea curățată. Indicatorii lipsă sau trunchiați rămân necunoscuți, nu devin `false`.

Semnificația indicatorilor este interpretarea dedusă din exportul CNAS; XSD-ul nu definește oficial pozițiile. `-1` este păstrat ca `true`, `0` ca `false`, iar valoarea lipsă sau `-` ca `null`. Denumirile afișate primesc sufixul ` +` pentru dagger, respectiv ` *` pentru asterisc, pe baza indicatorului sau a simbolului explicit din cod. Referințele din text, precum `(G55.1*)`, sunt păstrate.

| Parametru | Semnificație |
|---|---|
| `type` / `partnerCategory` | O singură sursă deja importată; implicit CLIN. Datele rămân în versiunea sursei. |
| `name`, `q` | Fragment din **denumirea curățată**, fără diferențe de majuscule sau diacritice. Array = OR. |
| `nameAll`, `qAll` | Toate fragmentele în aceeași denumire, indiferent de ordine. Array = AND. |
| `code` | Identificator complet exact, string sau array. |
| `parentCode` | Numai copiii direcți ai părintelui/părinților indicați. |
| `roots` | Un boolean: `true` pentru rădăcini, `false` pentru noduri cu părinte prezent. |
| `entityLevel` | Nivel XML, uzual 0 capitol, 1 grupă, 2 diagnostic. String sau array. |
| `isNormal` | Indicatorul 1: cod obișnuit. |
| `isDagger` | Indicatorul 2: etiologie / dagger. |
| `isAsterisk` | Indicatorul 3: manifestare / asterisc. |
| `isInjury` | Indicatorul 4: leziuni, otrăviri și alte consecințe ale cauzelor externe. |
| `isExternalCause` | Indicatorul 5: cauze externe și coduri complementare. |
| `isSequela` | Indicatorul 6: sechele. |
| `flagStatus` | `complete`, `incomplete` sau `absent`; string sau array. |
| `limit`, `start` | Paginare în potriviri: implicit 50, maximum 1000; start implicit 0. |

Indicatorii acceptă `true` / `false` sau array de booleeni ca string-uri. Un filtru `isSequela=false` exclude valorile necunoscute. Filtrele diferite se combină prin AND, array-urile obișnuite prin OR. Parametrii necunoscuți sunt respinși cu HTTP 400.

În ambele endpointuri, `totalCount` numără potrivirile înaintea paginării. **În `tree`, `limit` și `start` se aplică potrivirilor, apoi sunt adăugați părinții**, care pot crește numărul de noduri peste `limit`. `rows` conține rădăcinile arborelui rezultat; `nodeCount` numără toate nodurile returnate, iar `pagination: "matches"` explică această convenție. Părinții comuni sunt returnați o singură dată.

```http
GET /api/siui-data/cim10?nameAll[]=tulburare&nameAll[]=somatoforma&limit=50&start=0
GET /api/siui-data/cim10?isDagger=true
GET /api/siui-data/cim10?flagStatus=incomplete
GET /api/siui-data/cim10?roots=true
GET /api/siui-data/cim10?parentCode=5
GET /api/siui-data/cim10?parentCode=5_111
GET /api/siui-data/cim10/tree?name=nediferentiata&isNormal=true
```

Exemplu de răspuns pentru ultima căutare:

```json
{
  "success": true,
  "totalCount": 1,
  "rows": [
    {
      "code": "5",
      "name": "Tulburari mentale si de comportament",
      "children": [
        {
          "code": "5_111",
          "name": "Tulburari nevrotice, de stress si somatoforme (F40-F48)",
          "children": [
            {
              "code": "5_111_F45.1",
              "name": "Tulburare somatoforma nediferentiata",
              "children": []
            }
          ]
        }
      ]
    }
  ],
  "nodeCount": 3,
  "pagination": "matches"
}
```

Schema v5 construiește automat proiecția pentru versiunile **active deja importate**. Importurile ulterioare o reconstruiesc în aceeași tranzacție cu restul nomenclatoarelor; vechea versiune rămâne accesibilă până la activarea celei noi. Duplicatele de cod și ciclurile resping importul. Dacă sursa omite un părinte, nodul este păstrat ca rădăcină a unui subarbore, fără inventarea părintelui. Lipsa întregii secțiuni Cim10 produce o listă goală. Nu se folosește nomenclatorul ICD10 cu 999 de coduri ca substitut.

Exploratorul API include ambele endpointuri și toate filtrele de mai sus.

## Reuniunea nomenclatoarelor (schema v6)

`GET /api/siui-data/nomenclatures?type=ALL` listează toate tipurile de înregistrări, cu categoriile în care apar și `sourceCounts` (total, active, perioade invalide, asOf și data sursei pentru fiecare categorie). Aceste numărători sunt per sursă, nu suma distinctă a reuniunii. Enumerarea citește statisticile importurilor și nu scanează milioane de înregistrări. Acceptă numai type/partnerCategory, limit și start.

`GET /api/siui-data/nomenclatures/{kind}?type=CLIN` returnează identități comune cu variantele din categoria selectată. `type[]=CLIN&type[]=SPT` selectează reuniunea; `type=ALL` include toate categoriile. `partnerCategory` este alias. Selectarea categoriei este obligatorie pentru aceste două endpointuri.

Răspuns: `success`, `totalCount` (identități distincte), `rows`, `limit`, `start`, `types`. Un rând:

```json
{
  "id": 123,
  "kind": "Drug",
  "code": "W00000001",
  "source": "",
  "types": ["CLIN", "SPT"],
  "variants": [{
    "recordId": 456,
    "kind": "Drug",
    "attributes": {"code": "W00000001", "name": "Exemplu"},
    "types": ["CLIN", "SPT"]
  }]
}
```

Exemplul este ilustrativ. Codurile și ID-urile reale se citesc din răspuns. `id` identifică o entitate în baza curentă; pentru integrare și transfer între baze folosiți `kind` + `code` + `source`. Identitățile care dispar din toate categoriile sunt eliminate. Rândurile fără cod au identitate determinată din atributele relației, excluzând valabilitatea. Variantele identice se deduplică prin SHA-256 al reprezentării JSONB canonice, inclusiv copiii XML. Multiplicitatea originală este păstrată în `occurrences` din tabelul de apartenență.

Filtre: `code`, `source`, `name`, `nameAll`, `q`, `qAll`, `attr.<atribut>`, `expand=true|false`, `limit` (1–1000), `start`. Filtrele de text ignoră diacriticele și cazul; array-urile au OR, sufixul All are AND. `atDate` și `includeInactive` nu sunt acceptate: sunt disponibile numai datele valabile la import, fără câmpuri de valabilitate, cu excepția `PhysicianSpeciality`.

`expand=true` adaugă `references` fiecărei variante: atributul, tipul țintă, codul și înregistrările țintă active. Rezolvarea se face numai într-o categorie comună variantei și țintei. Referințele absente sunt vizibile cu `records: []`; nu sunt inventate. Expansiunea este pe un singur nivel și se execută după paginarea identităților.

Exemple:

```text
/api/siui-data/nomenclatures/Drug?type[]=CLIN&type[]=SPT&name=paracetamol&expand=true
/api/siui-data/nomenclatures/SickLeaveIndemnization?type=SICK&expand=true
/api/siui-data/nomenclatures/HospitalCase?type=SPT&expand=true
/api/siui-data/nomenclatures/Street?type=PARA&attr.city_code=4020&expand=true
/api/siui-data/nomenclatures/Physician?type=ALL&code=A72003
```

Endpointurile existente `records`, `services`, `drugs`, `simple-drugs`, `physicians` și `cim10` rămân proiecții pe versiunea categoriei cerute. Pentru reuniunea fără dublarea identităților folosiți `nomenclatures/{kind}`. API-urile de medici acceptă acum și `type=CLIN|PARA|SPT|MED`; PHYS rămâne implicit. SICK și SPT sunt acceptate de import, upload, liste, versiuni și WSM. `MED` este tip intern pentru fișierul general de medici, disponibil prin CLI/director/upload; pentru preluarea medicilor din bridge se folosește PHYS.

### Upload și versiuni

Pe lângă ZIP, `POST /api/siui-data/upload?type=SICK` acceptă `Content-Type: application/xml` sau multipart cu fișier `.xml`. Răspunde `202` cu importId; rezultatul se urmărește prin `imports/{id}`. Protecțiile sunt comune upload-ului, importului local, CLI-ului și WSM: lock PostgreSQL pe categorie, date de sursă monotone, SHA-256, verificare înainte de COPY, publicare atomică. Fișierul cu aceeași dată/mai vechi este `unchanged`, fără a reîncărca datele. Pentru PHYS datele CNAS/OPSNAJ se compară separat; o componentă mai veche este refuzată.

`DELETE /api/siui-data/imports/{id}` cere exclusiv sesiune locală WiseMED cu `user_type=-1`. Un administrator obișnuit, JWT sau principal WSM nu este suficient. Versiunile active și importurile în curs nu se pot șterge. Istoricul șters nu afectează catalogul comun curent.

Schema v8 păstrează exclusiv datele valabile la data importului (`asOf`). Nu există worker de reevaluare zilnică sau interogări istorice ale nomenclatoarelor. Un import nou înlocuiește atomic categoria, elimină datele și proiecțiile versiunii anterioare și curăță variantele comune orfane. Istoricul păstrează numai metadate, SHA-256 și numărători; celelalte categorii sunt păstrate. XML-urile expirate/viitoare sunt filtrate înainte de COPY, inclusiv elementele imbricate. Valabilitățile se consumă la citirea XML. Excepție: `PhysicianSpeciality` păstrează datele efective `validFrom`/`validTo` ale contractelor active în atribute și răspunsuri; nu se păstrează contractele expirate/viitoare sau istoric.

Exploratorul Debug încarcă automat lista din `nomenclatures?type=ALL` și afișează câte o rută concretă pentru fiecare nomenclator importat, cu categoriile disponibile. Exemplu: `GET /api/siui-data/nomenclatures/HealthDepartment?type=SPT`. Butonul de actualizare reîncarcă lista; ruta generică rămâne disponibilă.

În rutele cu tip de înregistrare variabil (`nomenclatures/{value}`, `records/{value}`, `physician-records/{value}`, `drug-records/{value}`), câmpul Tip nomenclator este un selector populat din datele importate; listele de medici și medicamente arată numai tipurile acceptate de ruta respectivă.


### Explorator de nomenclatoare

Pagina autentificată `/siui-data-explorer`, disponibilă în meniul principal sub „Versiuni nomenclatoare”, enumeră alfabetic nomenclatoarele importate. Filtrul de categorie permite reuniunea ALL sau o categorie individuală; grila afișează 50 de identități pe pagină, variantele lor și coloane dinamice, cu scroll în ambele direcții.

Pentru `nomenclatures/{kind}`, `q` caută în toate valorile câmpurilor, inclusiv coduri, numere și înregistrări copil, fără diferențe de majuscule sau diacritice. Cuvintele separate prin spațiu sunt obligatorii (maximum 8); `q[]` combină alternative cu OR, iar `qAll[]` impune toate expresiile. Numele cheilor JSON nu sunt căutate. `name` rămâne un filtru exclusiv pentru denumire. Exemplu: `/api/siui-data/nomenclatures/HealthDepartment?type=SPT&q=infectioase%201307.49&limit=50&start=0`.

Schema 9 adaugă un index GIN trigram peste valorile JSON, fără duplicarea documentelor în coloane suplimentare.

### Mapare ICD10 ↔ CIM10 și medicamente în context

Modulul `/siui-data-diagnoses` permite propuneri locale/AI, scoruri, revizuire umană și audit. API-urile noi sunt `diagnoses/icd10`, `diagnoses/cim10` și `diagnosis-mappings`; necesită `type` sau `partnerCategory`, inclusiv `ALL`. Căutările de diagnostice folosesc implicit toate relațiile actuale confirmate, inclusiv asocierile importate `related`; căutările de medicamente folosesc implicit doar `equivalent` și `cim_narrower`.

Rutele de căutare a medicamentelor acceptă `icd10Code`, `cim10Code`, `mappingStatus`, `minConfidence`, `relation`. Rezultatele explicite sunt primele; medicamentele fără nicio asociere de diagnostic rămân eligibile dacă respectă celelalte filtre și sunt la final. Paginarea se aplică după această ordonare. `diagnosisContextMatch=explicit|unrestricted` distinge situațiile. Lipsa asocierii nu reprezintă indicație medicală universală.

Contractul complet, semantica certitudinii, configurarea cheii OpenAI și regulile de actualizare sunt în [DIAGNOSIS-MAPPING.md](DIAGNOSIS-MAPPING.md).

### Integrarea contractelor de trimitere WiseMed

`GET simple-physicians?contractsOnly=1` exclude medicii fără contract asociat, înainte de numărare și paginare. Parametrul acceptă `0`/`1`; omiterea păstrează comportamentul anterior. Rândul complet include `association_validFrom` și, dacă există, `association_validTo`, normalizate `YYYY-MM-DD`. Se păstrează numai datele efective de valabilitate ale contractelor active la import.

Snapshoturile PHYS importate de versiunile care eliminau aceste date necesită reimport din XML/ZIP original. Pentru acest caz este permisă o reimportare cu aceleași date de ediție CNAS/OPSNAJ dacă lipsesc valabilitățile; sursele mai vechi rămân interzise. Nu se inventează valabilități din data importului.

### Compatibilitate cu rețetele WiseMed

`GET /api/siui-data/cldrugs` returnează câmpurile `d_*`, `clt_*`, `cld_*` folosite de rețetele WiseMed. JWT și drepturile API rămân obligatorii. Un rând reprezintă o variantă de compensare `CopaymentListDrug`; medicamentele fără compensare apar o singură dată. Relațiile de diagnostic/protocol nu multiplică rândurile. Prețurile și regulile se păstrează ca valori sursă, fără calcule de compensare.

Filtrele au aceleași nume ca în rânduri, cu subșiruri fără diferențe de caz/diacritice; alternativele chips separate prin `;` folosesc OR, câmpurile diferite AND. `_filter_nume_categorie_boala` caută denumirea categoriei de boală. Paginare: `start`/`skip` și `limit` (1–1000); `totalCount` este totalul filtrat. `type` selectează nomenclatorul (implicit CLIN). `fid`, `cmd`, `fisaid` și `retetaid` sunt parametri de transport WiseMed, fără efect asupra datelor publice.

### HTTPS terminat în nginx

Dacă nginx transmite HTTP către SIUI Data, configurați IP-ul imediat al proxy-ului în `modules.siui-data.trusted_proxies`. Implicit lista este goală; headerele de proxy nu sunt acceptate de la alte adrese.

```yaml
modules:
  siui-data:
    trusted_proxies: ["127.0.0.1", "::1"]
```

Exemplu pentru nginx pe aceeași mașină (adaptați portul backend):

```nginx
location / {
    proxy_pass http://127.0.0.1:19117;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Authorization $http_authorization;
}
```

Blocul trebuie să fie în serverul HTTPS nginx. Acesta suprascrie `X-Forwarded-Proto`, fără a prelua valoarea clientului. Dacă nginx este pe altă mașină/container, folosiți adresa lui văzută de backend, nu IP-ul clientului sau `X-Forwarded-For`. Backendul HTTP trebuie accesibil doar proxy-ului. Sunt acceptate IP-uri și CIDR-uri; listele de protocoale și headerele duplicate sunt respinse. Păstrați Host-ul public pentru verificarea Origin. Același mecanism se aplică JWT, emiterii tokenurilor, uploadurilor și operațiilor interne. După instalarea binarului actualizat și modificarea configurației, reporniți serviciul.

Cheia globală poate fi încărcată din `modules.siui-data.jwt_secret_file` (cale către un fișier privat cu minimum 32 octeți). Fișierul are prioritate față de variabila indicată de `jwt_secret_env`; un fișier lipsă/gol împiedică pornirea modulului. `jwt_secret_env` conține numele variabilei, niciodată cheia propriu-zisă. Configurația locală folosește un fișier cu permisiuni 0600, iar PHP păstrează aceeași cheie în include_all.php.

### CIM10 autocomplete cu părinți

`GET diagnoses/cim10?type=ALL&q=termen&includeParents=true` păstrează rândurile și
`totalCount` pentru potriviri și adaugă fiecărui rând `parents: [{code,name,parentCode}]`,
ordonat de la rădăcină la părintele direct. Sunt urmate exclusiv legăturile explicite
`parent_code`, cu protecție la cicluri și maximum 32 de niveluri. Părinții nu trebuie
să satisfacă textul căutat; trebuie să aparțină categoriilor cerute. `limit/start` se
aplică potrivirilor, nu părinților. Implicit câmpul nu este returnat. Opțiunea este
booleană și este acceptată numai pe `diagnoses/cim10`; este disponibilă și în Debug.

### Import legături CID10–ICD10 din JSON

Pe serverul destinație, importați mai întâi nomenclatoarele ICD10 și CIM10. Apoi, în pagina `/siui-data-diagnoses`, apăsați **Încarcă JSON…**, selectați același fișier JSON cu asocierile și apăsați **Importă asocierile din fișier**. Endpoint: `POST /siui-data-diagnoses/import`, corp JSON brut (maximum 32 MiB), sesiune locală de administrator, HTTPS și antet `X-SIUI-Internal: 1`.

Formatul este `locale: "ro"`, `revision: "10"`, `diagnoses: {cod: {code, details: {code, cod999: {code}}}}`. Metadatele suplimentare sunt acceptate ca date. `details.cod999.code` identifică exact codul numeric ICD10 din SIUI; cheia diagnosticului identifică exact codul CIM10 sau sufixul alfanumeric al codului compozit. Marcajul † este normalizat la +; marcajele + și * rămân distincte. Nu se deduc legături din morbidity, denumiri ori coduri părinte.

Importul adaugă asocieri `confirmed`, relație `related`, sursă `manual`, model `file:cod999`, cu audit și amprentele nomenclatoarelor curente. Scorul 1 indică prezența explicită în fișier, nu echivalență clinică. Toate legăturile existente sunt păstrate, inclusiv cele respinse și propunerile. Reimportul nu creează duplicate. Salvarea este atomică.

Răspunsul `data` conține `diagnoses`, `withoutLink`, `matched`, `imported`, `existing` și lista `unresolved` (cod alfanumeric și cod numeric negăsite în nomenclatoarele curente). `matched` numără perechile SIUI, inclusiv când un cod alfanumeric apare în mai multe coduri compozite. Diagnosticele cu `cod999: null` sunt omise și numărate separat.

### Căutare ICD10 în context CIM10

`GET /api/siui-data/diagnoses/icd10?type=ALL&cim10Code=A00&q=holera` returnează numai codurile ICD10 asociate codului CIM10 și care corespund textului. `cim10Code` acceptă codul compozit complet sau codul alfanumeric exact; † este normalizat la +. Implicit sunt incluse toate tipurile de relații confirmate și actuale, inclusiv asocierile `related` importate. Filtrul explicit `relation` restrânge în continuare rezultatele; regulile căutării medicamentelor rămân neschimbate.

Dacă `q` începe cu `*` (după eliminarea spațiilor inițiale), filtrul `cim10Code` este ignorat și primul `*` este eliminat din text: `cim10Code=A00&q=*diabet` caută diabet în toate codurile ICD10 din categoria selectată. `q=*` afișează toate codurile din categorie, cu paginare. Pentru mai multe valori `q`, un prefix `*` în oricare dintre valori dezactivează contextul CIM10 pentru întreaga cerere.

Căutarea contextuală funcționează identic pentru `diagnoses/cim10` cu `icd10Code` și `diagnoses/icd10` cu `cim10Code`:

- `q=cap`: numai diagnosticele asociate contextului care conțin „cap”; fără text, numai relațiile contextului.
- `q=%2Bcap` (textul `+cap`): relațiile potrivite primele, apoi diagnosticele fără nicio legătură înregistrată. Ambele grupuri respectă textul și celelalte filtre. În fiecare grup se sortează crescător după codul complet; gruparea se aplică înainte de `limit`/`start`.
- `q=*cap`: caută „cap” în toate diagnosticele din categoria selectată, ignorând contextul; ordinea este crescătoare după cod.

Prefixul este eliminat din text după eliminarea spațiilor inițiale. `q=%2B` și `q=*` selectează același mod fără filtru textual. În URL, `+` trebuie transmis ca `%2B` (sau prin `URLSearchParams`), altfel este decodat ca spațiu. La mai multe valori `q`, `*` are prioritate pentru întreaga cerere, apoi `+`; textele rămân alternative OR. Fără context, prefixele sunt eliminate și se caută în toate diagnosticele care respectă filtrele.

„Nealocat” înseamnă fără nicio legătură înregistrată, indiferent de categorie, stare sau relație. Propunerile, respingerile, legăturile învechite și cele către alte coduri nu sunt tratate ca absență a mapării. Fără mapări importate, căutarea contextuală normală este goală; `+` și `*` permit căutarea în diagnosticele nealocate.


## Protocoale terapeutice: PDF original și descărcare 24 ore

Pagina `/siui-data-protocols` permite upload PDF și verificare/import de la CNAS.
Se extrag paginile originale și textul separat; se păstrează numai documentul
actual per cod, fără istoric. Necesită Poppler (inclus în imaginea Docker SIUI Data).

`GET /api/siui-data/protocols/download-url?code=A001E` (sau `?id=...`) returnează
`data.url`, `expiresAt` și `expiresIn=86400`. Linkul poate fi deschis fără sesiune;
la actualizarea protocolului returnează forma curentă. `id` acceptă UUID-ul
protocolului importat sau ID-ul numeric al entității din nomenclator.

Import administrator: `POST /api/siui-data/protocols/import?sourceDate=2026-10-01`,
multipart `file`; scanare: `POST /api/siui-data/protocols/scan`. Ambele returnează
202; progresul și rezultatul se citesc prin `GET /api/siui-data/protocols/job`.
Lista este la `GET /api/siui-data/protocols`, iar textul la
`GET /api/siui-data/protocols/document?code=A001E`.

## Date legislative HG 720/2008

Ruta separată `/api/siui-data/legislation/hg-720-2008` expune subliste, grupe de boli, programe și relații DCI/ATC, cu clauzele legale și sursa. Importul PDF înlocuiește atomic numai acest set legislativ. Vezi [contractul și instrucțiunile de import](Legislation.md).
