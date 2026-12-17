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
      "comments": ["Fisa 123"],
      "items": [{"name":"Consultatie","unit_price":"100.00","quantity":"1.000","unit":"buc","vat_group":5}],
      "payment": "card"
    }
  }
}
```

Prețurile și cantitățile sunt șiruri zecimale (maximum 2, respectiv 3 zecimale),
nu float JSON. `unit_price` este prețul unitar, nu prețul întregii linii.
TVA omis sau 0 pe articol folosește grupa implicită a casei. Plată: cash / card.
Comentariile și CIF-ul sunt trimise în comenzile dedicate ale bonului.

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
