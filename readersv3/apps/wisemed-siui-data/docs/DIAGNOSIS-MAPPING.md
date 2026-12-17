# ICD10 CNAS ↔ CIM10

Pagina internă `/siui-data-diagnoses` este disponibilă administratorului autentificat în WiseMED, din meniul principal „Mapare ICD10 ↔ CIM10”. Codul ICD10 din acest export CNAS este numeric; nu este codul alfanumeric WHO. Segmentele numerice ale codurilor CIM10 nu reprezintă o cheie către ICD10.

## Revizuire

Pentru fiecare ICD10 se păstrează o evaluare și zero sau mai multe corespondențe CIM10. Fiecare corespondență are scor 0–1, relație, justificare, proveniență, model/prompt, amprentele definițiilor, revizie, autor și dată. Scorul este o estimare necalibrată, NU o probabilitate clinică sau o certificare WHO/CNAS.

Relațiile sunt orientate din ICD10 către CIM10:

- `equivalent`: același domeniu conceptual;
- `cim_narrower`: CIM10 este mai specific;
- `cim_broader`: CIM10 este mai general;
- `related`: asociere fără echivalență.

Stările sunt `suggested`, `confirmed`, `rejected`. „Elimină” exclude legătura din căutările contextuale și păstrează o decizie de respingere pentru audit și pentru a preveni reapariția automată. Revizorul poate adăuga manual, modifica, confirma sau reconfirma o legătură. Actualizările cer revizia afișată; un conflict returnează 409. Reluarea procesării automate nu suprascrie deciziile umane. Istoricul păstrează valorile înainte și după fiecare modificare.

Importul actualizează tranzacțional definițiile curente. Schimbarea sau dispariția unui cod invalidează folosirea legăturilor anterioare; pagina le afișează ca `stale` până la reverificare. Istoricul mapărilor este separat de nomenclatoarele curente și nu reintroduce diagnostice vechi în API-urile de date curente.

## Procesare

- **Locală:** pentru fiecare ICD10 caută candidați prin index trigram; identitatea etichetelor produce o propunere 0,95, iar similitudinea lexicală produce numai `related`, cel mult 0,65. Maximum 5 propuneri/cod; lipsa candidaților se înregistrează explicit. Acestea nu sunt mapări clinice validate.
- **AI:** OpenAI, model configurabil, implicit `gpt-5-mini`. Cheia se introduce în Setup SIUI Data (`ai_api_key`) sau în variabila serverului `WISEMED_SIUI_AI_API_KEY`. Câmpul gol păstrează cheia; aceasta nu este returnată de API și fișierul de configurare are permisiuni 0600. Se transmit numai coduri/denumiri de nomenclator și candidații, fără date de pacienți.
- Răspunsul AI folosește JSON Schema strict și coduri permise. Codurile inventate, duplicatele contradictorii și răspunsurile trunchiate sau refuzate nu sunt acceptate. Duplicate identice ca relație sunt reunite cu scorul minim. Modelul poate să se abțină; scorurile sale nu sunt calibrate pe un set clinic de referință.
- Se oferă 80 de candidați locali, cu maximum 80 de corespondențe într-un răspuns. Aceasta este o etapă de propunere, nu o verificare exhaustivă a întregului CIM10; sinonimele sau corespondențele lipsă se completează prin revizuire/manual. „unmapped” nu dovedește absența unei corespondențe.
- Procesarea folosește un singur lot activ, cu blocare PostgreSQL între instanțe și 1–8 cereri AI paralele configurabile (implicit 4; GPT-5 folosește efort low, configurabil), limită explicită de coduri (implicit 50), timeout, progres persistent, tokenuri raportate și anulare după codul curent. Erorile de acces, transport sau cotă opresc lotul pentru a evita consumul repetat inutil; un răspuns nevalid pentru un cod este înregistrat ca eșec individual, fără a bloca restul codurilor. Repornirea unui lot sare codurile procesate pentru aceleași amprente de sursă/candidați, mod și model. „Analizează acest cod” permite reprocesare explicită. Nu există reluare automată a cererilor plătite cu rezultat incert.

## API de citire

Toate rutele cer autentificarea SIUI Data. `type`/`partnerCategory` este obligatoriu; `ALL` selectează reuniunea. Codurile contextuale sunt exacte; descendenții și intervalele WHO nu sunt extinse implicit.

```text
GET /api/siui-data/diagnoses/icd10?type=ALL&q=bronhiilor
GET /api/siui-data/diagnoses/icd10?type=CLIN&cim10Code=2_38_C34.9
GET /api/siui-data/diagnoses/cim10?type=CLIN&icd10Code=111
GET /api/siui-data/diagnosis-mappings?type=ALL&icd10Code=111
```

Exemplele de coduri compuse sunt ilustrative; se aleg codurile reale din lista CIM10. Listele au `rows`, `totalCount`, `limit` (implicit 50, maxim 1000), `start`. Căutarea diagnosticelor acceptă `code`, `q`, codul nomenclatorului opus, `mappingStatus`, `minConfidence`, `relation`. Căutarea diagnosticelor folosește implicit numai legături actuale `confirmed`, cu toate tipurile de relații (inclusiv `related`); `relation` poate restrânge rezultatele. `mappingStatus=suggested|all` permite explorarea explicită a propunerilor; legăturile respinse sunt întotdeauna excluse din context.

`diagnosis-mappings` expune inclusiv legăturile respinse/învechite pentru transparență și filtrează prin `icd10Code`, `cim10Code`, `status`, `minConfidence`, `relation`. Nu trebuie folosită o legătură `stale` pentru recuperare clinică.

## Medicamente în context

`drugs`, `simple-drugs`, `drug-relations`, `drug-compensations` acceptă `icd10Code`, `cim10Code`, `mappingStatus`, `minConfidence`, `relation`. Celelalte filtre rămân obligatorii și se combină prin AND. Mai multe coduri în același parametru folosesc OR; ICD10 + CIM10 în aceeași cerere cer intersecția.

```text
GET /api/siui-data/drugs?type=CLIN&icd10Code=102&name=sorafenib
GET /api/siui-data/drugs?type=CLIN&cim10Code=COD_CIM10&minConfidence=0.8&limit=50&start=0
```

Se folosesc numai relații explicite CNAS din `ActSubstICD10` sau atributele `hgIcd10` / `icd10` ale relațiilor/protocoalelor de medicamente. `DiseaseCategory` nu este echivalată cu ICD10.

La cererea operatorului, medicamentele fără **nicio** asociere explicită cu un diagnostic rămân eligibile pentru orice context, dacă îndeplinesc restul filtrelor. Sortarea pune întâi potrivirile explicite, apoi medicamentele fără asocieri, iar paginarea se aplică după această sortare. `diagnosisContextMatch` este `explicit` sau `unrestricted`. Acesta din urmă înseamnă lipsa restricției în nomenclator, NU indicație terapeutică pentru orice boală. Medicamentele legate de alte diagnostice sunt excluse. Fără un filtru de context, comportamentul obișnuit rămâne neschimbat.

În rutele plate se păstrează relațiile compatibile sau fără un diagnostic propriu ale medicamentelor selectate; rândurile cu alte diagnostice explicite sunt excluse. Relațiile generice de compensare nu primesc un diagnostic inventat. Ruta `drugs` returnează documentul complet al medicamentului selectat; nu trunchiază celelalte câmpuri ale documentului.

## Administrare internă

Rutele `/siui-data-diagnoses/review`, `/jobs`, `/audit` sunt separate de API-ul public. Mutările cer sesiune locală de administrator, HTTPS, origine validă și `X-SIUI-Internal: 1`; JWT/API și identitățile WSM nu pot aproba mapări. `PUT /review` confirmă, `DELETE /review` respinge; corpul include `icd10`, `cim10`, `confidence`, `relation`, `rationale`, `revision`, `status`. `POST /jobs` primește `mode: lexical|ai`, `codes: []`, `limit`, `force`. `DELETE /jobs?id=...` cere anularea.

Referințe metodologice: [clasificările WHO](https://www.who.int/standards/classifications/classification-of-diseases), [WHO-FIC mapping guide](https://cdn.who.int/media/docs/default-source/classification/who-fic-network/whofic_terminology_mapping_guide.pdf), [GPT-5 mini](https://developers.openai.com/api/docs/models/gpt-5-mini), [Structured Outputs](https://developers.openai.com/api/docs/guides/structured-outputs). Modulul nu reprezintă o mapare oficială WHO sau CNAS.

## Prefixe în căutarea diagnosticelor

Căutarea contextuală funcționează identic pentru `diagnoses/cim10` cu `icd10Code` și `diagnoses/icd10` cu `cim10Code`:

- `q=cap`: numai diagnosticele asociate contextului care conțin „cap”; fără text, numai relațiile contextului.
- `q=%2Bcap` (textul `+cap`): relațiile potrivite primele, apoi diagnosticele fără nicio legătură înregistrată. Ambele grupuri respectă textul și celelalte filtre. În fiecare grup se sortează crescător după codul complet; gruparea se aplică înainte de `limit`/`start`.
- `q=*cap`: caută „cap” în toate diagnosticele din categoria selectată, ignorând contextul; ordinea este crescătoare după cod.

Prefixul este eliminat din text după eliminarea spațiilor inițiale. `q=%2B` și `q=*` selectează același mod fără filtru textual. În URL, `+` trebuie transmis ca `%2B` (sau prin `URLSearchParams`), altfel este decodat ca spațiu. La mai multe valori `q`, `*` are prioritate pentru întreaga cerere, apoi `+`; textele rămân alternative OR. Fără context, prefixele sunt eliminate și se caută în toate diagnosticele care respectă filtrele.

„Nealocat” înseamnă fără nicio legătură înregistrată, indiferent de categorie, stare sau relație. Propunerile, respingerile, legăturile învechite și cele către alte coduri nu sunt tratate ca absență a mapării. Fără mapări importate, căutarea contextuală normală este goală; `+` și `*` permit căutarea în diagnosticele nealocate.
