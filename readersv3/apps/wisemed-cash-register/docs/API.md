# API și WSM

Bază: `/api/cash-register/`. JSON, sesiune WiseMED sau principal WSM verificat.
Configurarea și testul unei configurații nesalvate necesită administrator.
Administratorul vede istoricul tuturor surselor și poate selecta explicit `?owner=...`
pentru recuperare/anulare din Debug. Utilizatorii obișnuiți nu pot schimba proprietarul.
Istoricul/bonurile sunt izolate pe principal (`tenant_id` + `subject` în WSM).
Nu se acceptă parole ori identități WSM din corpul unei cereri.

| Metodă | Rută | Acțiune |
|---|---|---|
| GET | devices | Case denumite, stare, identificare, TVA; fără parole |
| PUT | devices | Înlocuiește lista de configurări, după validare; admin |
| GET | ports | Porturi seriale din sistem |
| POST | test | Probează o configurare Device nesalvată; admin |
| POST | devices/{id}/test | Identificare și TVA, corp `{}` |
| POST | devices/{id}/status | Starea fiscală din casa conectată, corp `{}` |
| POST | receipts | Trimite asincron un bon; păstrează operation_id |
| GET | operations | Ultimele 100 de operații ale apelantului |
| GET | operations/{id} | Stare, eroare, numere fiscale primite de la casă |
| POST | operations/{id}/recover | Reia bonul existent numai dacă starea permite |
| POST | operations/{id}/retry | Alias pentru recover |
| POST | operations/{id}/cancel | Anulează bonul deschis, corp `{"confirm":true}` |

Stări: `queued`, `sending`, `completed`, `unknown`, `not_sent`, `recovering`,
`retrying`, `cancelling`, `cancelled`. Un răspuns 202 este acceptarea operației,
nu confirmarea emiterii bonului. Consultați GET până la starea finală. `unknown`
înseamnă că trebuie solicitată recuperarea după remedierea problemei fizice.
`not_sent` confirmă că nu a fost trimisă nicio comandă fiscală și permite retry.
Răspunsurile de eroare conțin `error`. Starea `completed` poate include `fiscal`:
`number`, `z`, `fiscal_number`, `items`, `amount`, `paid`, `open` citite din casă.

Exemplu de trimitere prin mecanismul comun WSM (învelișul de rutare al WSM rămâne
cel standard; obiectul de mai jos reprezintă comanda și argumentele API):

```json
{
  "command": "api.request",
  "args": {
    "method": "POST",
    "path": "/api/cash-register/receipts",
    "body": {
      "operation_id": "incasare-123",
      "device_id": "receptie",
      "fiscal_code": "RO12345678",
      "comments": ["ID fisa: 26200"],
      "items": [{"name":"Consultatie","unit_price":"100.00","quantity":"1.000","unit":"buc","vat_group":5}],
      "payment": "card"
    }
  }
}
```

Prețurile și cantitățile sunt șiruri zecimale (maximum 2, respectiv 3 zecimale),
nu float JSON. `unit_price` este prețul unitar, nu prețul întregii linii.
TVA omis sau 0 pe articol folosește grupa implicită a casei. Plată: cash / card.
Comentariile și CIF-ul sunt trimise în comenzile dedicate ale bonului. Pentru a afișa fișa, trimite în `comments` o linie cu ID-ul fișei curente. În Debug, câmpul opțional „ID fișă” generează această linie în ambele moduri. La o operație nouă, câmpul se golește pentru a evita reutilizarea fișei anterioare.

Recuperare: `api.request` cu method POST, path
`/api/cash-register/operations/incasare-123/recover`, body `{}`.
Anulare: aceeași rută terminată în `/cancel`, body `{"confirm":true}`.
Poll: method GET, path `/api/cash-register/operations/incasare-123`.
Dacă bonul este deja închis, recover returnează rezultatul existent fără vânzare;
cancel este refuzat. Nu trimiteți un ID nou pentru a ocoli o eroare incertă.

Configurare Device:

```json
{"id":"receptie","name":"Receptie principala","type":"datecs-ro","port":"COM3","baud_rate":9600,"data_bits":8,"parity":"none","stop_bits":"1","encoding":"windows-1250","timeout_ms":5000,"vat_group":5,"operator":1,"password":"0001","pos":1,"enabled":true}
```

ID-ul stabil rutează operațiile; numele configurabil apare în lista de case,
interfață și WSM. Pentru o casă diferită se trimite alt device_id, în aceeași instanță.

## Mod și denumiri lungi

Pe fiecare dispozitiv, `mode` implicit este `fiscal-printer`. Valoarea `cash-register` activează emiterea PLU pentru modelul DP25 RO suportat. `long_names` implicit este `truncate`; valoarea `error` respinge denumirile prea lungi înainte de emitere. Câmpul `model` selectează profilul returnat de `GET /api/cash-register/models`. `dp25-ro-2018` limitează denumirile la 72 caractere / 72 octeți și indică 42 caractere pe rând. `dp50-ro-legacy` are profil de text de 22 caractere / 22 octeți, dar emiterea este blocată deoarece protocolul acestei generații nu este implementat. Valoarea absentă păstrează profilul RO existent (72 octeți); nu detectează automat modelul. Limitele de octeți sunt limite conservatoare ale utilitarului. Lățimea rândului nu trunchiază denumirile. Trunchierea nu taie caractere multioctet și nu elimină spații.

## Citire catalog PLU și asociere servicii

Necesită `model: dp25-ro-2018`. Aceeași autentificare locală/WSM ca celelalte operații.

- `POST devices/{id}/catalog` cu `{"start":1,"limit":100}`: `products`, `total`, `next` (absent la final). Repetă cu `start: next`. Paginile sunt citiri live, nu un snapshot atomic între cereri.
- `POST devices/{id}/match-services` (administrator) cu `{"services":[{"code":"1","name":"VSH","cash_price":"20.00"}]}`: asociază codul numeric cu PLU din casă și întoarce `matched` sau `price_differs`, serviciul și produsul. Maximum 100 servicii/cerere. Zerourile inițiale sunt normalizate; coliziunile sunt respinse. Erorile de citire nu sunt interpretate ca produse inexistente.

Serviciile și prețurile cash se furnizează în cerere; nu este încă legat un endpoint WiseMed de descărcare automată. Comparația nu persistă și nu publică modificări. Catalogul are acces serial exclusiv per casă și buget de 60 secunde/cerere. Emiterea prin PLU folosește endpointul `receipts-plu`. Acțiunile de citire/comparație sunt disponibile în Debug.

## Publicare produs PLU

`POST devices/{id}/publish-product`, administrator, model `dp25-ro-2018`. Corp: `confirm:true`, `product` complet și fie `create:true`, fie `expected` (produsul complet primit la citire). `product` include `code`, `name`, `price`, `vat_group`, `department`, `group`, `price_type`, `unit`, `stock` și `barcodes` (patru șiruri). Pentru actualizarea prețului, copiază produsul citit în `product` și schimbă doar `price`; păstrează originalul în `expected`.

Se verifică existența și snapshotul, se scrie o singură dată și se recitește. Rezultate: `confirmed`, `unchanged`, `not_sent`, `unknown`. Erorile întorc HTTP 409 și corpul rezultatului; `unknown` cere recitirea catalogului înaintea unei noi încercări. Nu există reluare automată. Un produs deja identic nu este rescris. Trunchierea aplicată este indicată prin `original_name`. Nu se modifică produse cât există bonuri deschise/pending. Publicarea este per produs, nu tranzacție pentru un catalog întreg. Stock este absolut, fără flag de adunare; intervalul transmis acceptat de implementare este 0.001–99999.999 conform protocolului consultat. Dacă stocul citit este zero, publicarea este refuzată; nu se inventează stoc pentru o actualizare de preț.

Compararea și scrierea nu pot fi atomice față de programe externe sau modificări manuale la casă; utilitarul trebuie să fie singurul gestionar al catalogului în timpul publicării. Acțiunea este disponibilă și în Debug. Nu a fost verificată pe hardware fizic.

## Bonuri prin PLU

`POST /api/cash-register/receipts-plu`, prin HTTP sau WSM, necesită pe dispozitiv `mode: cash-register`, `model: dp25-ro-2018`. Exemplu:

```json
{"operation_id":"plu-bon-1","device_id":"receptie","items":[{"plu":"1"},{"plu":"2","quantity":"1.000"}],"payment":"cash"}
```

Cantitatea omisă devine 1.000. Denumirea, TVA-ul și unitatea sunt citite din casă. Pe Daisy Compact M, câmpul opțional `unit_price` stabilește prețul unitar doar pentru bonul curent (de exemplu `{"plu":"1","unit_price":"25.50"}`). Dacă lipsește, se folosește prețul din casă. Un preț zero în catalog necesită introducerea unui preț pozitiv. Endpointul întoarce 202 cu operația, iar urmărirea, recuperarea și anularea folosesc aceleași endpointuri ca bonurile Fiscal Printer. Sunt păstrate CIF-ul și comentariile opționale. Nu sunt acceptate bonuri mixte cu articole libere și PLU.

Comanda 58 trimite codul și cantitatea. Pentru un preț manual pe Daisy adaugă `@Price`, fără să modifice produsul din catalog. Snapshotul citit se salvează în checkpoint înaintea emiterii. Înaintea fiecărei vânzări PLU se recitesc numele, TVA-ul și prețul; o diferență oprește emiterea/recuperarea. O vânzare deja confirmată prin contoarele bonului nu este repetată. Accesul extern simultan la catalog nu poate fi serializat de utilitar; totalul este verificat înaintea plății. Testele folosesc o casă simulată; acceptanța hardware rămâne necesară.

## Daisy Compact M România

`type: daisy-ro`, `model: daisy-compact-m-ro`; implicit `mode: fiscal-printer`. `department` selectează departamentul pentru vânzările libere (implicit 1). `POST devices/{id}/departments` citește numărul de departamente prin comanda 128 și lista prin 131 R. Întoarce `{id,name,vat_group,unit}`; codul F exclude doar departamentul inexistent, iar erorile de comunicație opresc cererea. În configurare, salvează casa și apasă „Citește departamentele din casă”; alegerea numelui selectează și TVA-ul citit. Lista nu reconfigurează casa.

Daisy folosește o implementare serială separată. Identificare: 90; cote TVA: 97 (fără raport tipărit); stare: 76 T; anulare: 130. Fiscal Printer tipărește denumirea ca text fiscal, apoi înregistrează vânzarea în departamentul ales, cu preț liber. Departamentul trebuie să aibă TVA-ul configurat; utilitarul nu îl modifică implicit. În Debug, câmpul CUI corespunde lui `fiscal_code` pentru ambele tipuri de bon. Daisy caută codul exact, inclusiv prefixul RO. Dacă lipsește, utilitarul înregistrează doar codul prin comanda 152 și îl recitește înainte de a deschide bonul. Datele cumpărătorilor existenți se păstrează. Dacă verificarea eșuează, operația rămâne `not_sent`. Un câmp gol omite cumpărătorul. Casa trebuie pusă în modul PC.

Catalogul, asocierea, publicarea și bonurile PLU folosesc aceleași endpointuri. Maximum 30.000 PLU; o singură valoare barcode; TVA și unitatea provin din departament. Grupul intern este 1 și price_type 0; opțiunile nesuportate sunt respinse. Citirea catalogului enumeră lista în bugetul de 60 secunde înainte de paginare; timeoutul nu returnează catalog incomplet drept succes.

Recuperarea articolelor verifică seria, ultimul document, raportul fiscal și contoarele. Confirmarea pierdută a închiderii nu este dedusă automat: se cere verificare pe dispozitiv, fără emiterea altui bon. `fiscal.number` este numărul documentului citit cu 113; `fiscal.z` este ultimul raport din memorie (64), iar `fiscal.fiscal_number` este citit din confirmarea închiderii (56), când aceasta există. Nu se inventează numere fiscale.

Pentru sume nenule în răspunsurile Daisy se cere separator zecimal explicit; formatele fără separator sunt respinse, fără presupuneri lei/bani. Firmware-ul și codarea trebuie verificate pe casa reală.

### Find cash register (Datecs and Daisy)

Admin-only `POST /api/cash-register/find` with `{"port":"COM3","exhaustive":false}` starts an asynchronous identification scan. Read progress using `GET /api/cash-register/find/{id}`; stop with `POST /api/cash-register/find/{id}/cancel`. Jobs are isolated by owner. Optional `timeout_ms` is 250–2000 (default 600).

Both supported Datecs RO extended and Daisy RO protocols are tried: 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200 baud; 5–8 data bits; none/even/odd parity; 1, 1.5, 2 stop bits. Unsupported OS/adapter combinations are skipped. Only identification command 90 is sent; two checksum-validated replies are required. Default stops on the first match; exhaustive mode records all working combinations. These are working communication settings, not necessarily a unique measurement of the hardware configuration. Exact model identification depends on firmware; choose the model separately. Legacy Datecs protocols outside the implemented extended protocol are not detected.

States: running, found, not_found, cancelled. Results contain type, baud_rate, data_bits, parity, stop_bits and available identity. A scan reserves its port and refuses pending receipts. Configuration is not saved automatically. The configuration screen provides progress, cancellation and Apply controls. Real hardware verification is still required.
