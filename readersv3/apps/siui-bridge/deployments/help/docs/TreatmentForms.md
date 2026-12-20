# Formulare de tratament special — SiuiTreatmentFormWS

Contract: PIAS 3.7.34 (20.10.2026), §5.29, WSDL 14.10.2026 și
TherapeuticalFormRequest.xsd din StructuriRaportare 29.10.2026.

## Transport și acces

SOAP 1.1 RPC/encoded, namespace
`http://specialFiles.webservices.utils.svapnt.siveco.ro`, SOAPAction gol.
Destinație: `base_url + /svapntws/services/SiuiTreatmentFormWS`, implicit
`https://siui.e-pias.ro/svapntws/services/SiuiTreatmentFormWS`.
Folosește certificatul, credențialele și sesiunea OCSP SIUI existente.

Toate rutele sunt POST `/api/siui/tratament/<metodă>`, accesibile cu sesiune,
JWT HTTPS sau prin adaptorul WSM `api.request`. Corpul comun conține un
`operation_id` stabil și `parameters`. Metodele de scriere cer administrator.
Nu sunt operații DocMED și nu folosesc împachetarea CMS/ZIP din sendReport.

| Metodă | Parametri, în ordinea WSDL | Rezultat |
|---|---|---|
| sendTreatmentForm | formTypeCode, providerCode, cid, xmlForm | refID |
| confirmTreatmentForm | formTypeCode, providerCode, stencilNo, cid, refID | PDF Base64 |
| interruptTreatmentForm | formTypeCode, providerCode, stencilNo, cid, refID | PDF Base64 |
| interruptTreatmentFormWithReason | formTypeCode, providerCode, stencilNo, cid, refID, interruptionReasonCode | PDF Base64 |
| getJustificationTreatmentForm | formTypeCode, providerCode, cid, fromDate, toDate, refID | PDF Base64; citire |

Toți parametrii sunt string; fromDate/toDate sunt XML dateTime.
`interruptionReasonCode` se alege din nomenclatorul TreatmentDiscontinuationReasons.
Codurile de formular/schemă trebuie preluate din nomenclatoarele valabile.

## Transmitere prin câmpuri

`sendTreatmentForm` acceptă alternativ `fields`, cu structura XML reprezentată
prin obiecte. `fields` și `parameters` se exclud reciproc. Serverul construiește XML
și derivă formTypeCode, providerCode și cid din aceleași câmpuri.

```json
{
  "operation_id": "formular-demo-001",
  "fields": {
    "providerCode": "123", "providerName": "FURNIZOR EXEMPLU",
    "insuranceHouse": "CAS-DJ", "contractNo": "CONTRACT-EXEMPLU",
    "contractType": "CLIN", "formDate": "2026-12-10",
    "formType": "J05AP", "stencilNo": "AB123",
    "therapeuticalForm": {
      "AppID": "formular-demo-001", "medicalSheetDate": "2026-12-10",
      "pid": "1000000000000", "cid": "12345678901234567890",
      "diseaseCategoryCode": "G4", "schemaCode": "J05AP.26-G4-E",
      "treatmentState": "0", "startDate": "2026-12-10", "endDate": "2027-03-04"
    }
  }
}
```

Exemplu sintetic de structură, fără valoare de recomandare medicală; identitățile,
contractul, schema și perioada se înlocuiesc cu datele reale autorizate.

Pentru XML avansat se trimit exact `formTypeCode`, `providerCode`, `cid`, `xmlForm`
în `parameters`. `xmlForm` este XML simplu în namespace `http://www.cnas.ro/siui/2.0`.
Antetul și CID-ul trebuie să corespundă parametrilor exteriori.

Validarea XSD se execută înainte de înregistrarea cererii și din nou înainte de
contactarea CNAS. DTD/directivele, namespace-ul incorect, câmpurile necunoscute,
datele invalide și endDate anterior startDate sunt respinse. Limita XML: 1 MiB;
răspunsul SOAP folosește limita SIUI existentă de 1 MiB.
`treatmentState`: 0 inițiere, 1 continuare, 2 întrerupere.

## Confirmare și rezultate

Cererea întoarce `call.id`. Se urmărește prin `GET /api/siui/calls/{id}`.
La transmitere, `result.treatment.refID` și `result.values[0]` păstrează referința CNAS.
Înregistrarea nu confirmă automat tratamentul.

```json
{
  "operation_id": "confirmare-demo-001",
  "parameters": {
    "formTypeCode": "J05AP", "providerCode": "123", "stencilNo": "AB123",
    "cid": "12345678901234567890", "refID": "REFERINTA_RETURNATA_DE_CNAS"
  }
}
```

PDF-urile sunt decodificate din Base64, verificate pentru antet PDF și salvate local.
`result.file` permite descărcarea în fragmente prin endpointul existent
`/api/siui/calls/{id}/file?offset=0`. Baza de date nu păstrează PDF-ul Base64 în
rezultatul de polling. Arhiva History include XML-ul original și PDF-ul;
PDF-ul este transportat în History ca application/octet-stream cu extensia .pdf,
pentru compatibilitate cu receptorii existenți.

Repetarea aceluiași operation_id cu același conținut urmărește apelul existent;
conținutul diferit produce conflict. Nu există retrimitere automată către CNAS.
O scriere cu rezultat ambiguu, răspuns gol sau PDF neconform rămâne `unknown`.

## Interfață

Debug → **FORMULARE DE TRATAMENT**. Transmiterea are câmpuri individuale în română,
secțiune pacient/tratament, date calendaristice și listă pentru starea tratamentului.
Câmpurile opționale sunt separate. După succes, **Pregătește confirmarea formularului**
completează refID, furnizorul, CID-ul, parafa și tipul de formular; operatorul apasă
explicit transmiterea confirmării. PDF-ul este disponibil în rezultatul apelului.
Toate cele cinci metode sunt prezente în catalog și OpenAPI.

Verificări locale: XSD real, transport SOAP simulat, acces, deduplicare, erori ambigue,
persistență/descărcare PDF și teste DOM transmitere → confirmare. Nu s-au trimis
formulare reale în CNAS pentru verificarea implementării.

## Cardul pacientului și PDF-ul original

Contractul `SiuiTreatmentFormWS` (§5.29 din specificația PIAS 3.7.34) cere CID,
nu o semnătură cu cardul pacientului. Se păstrează autentificarea furnizorului
(certificat / sesiune SIUI). Semnarea declarației pacientului este separată.

`confirmTreatmentForm` întoarce documentul oficial PDF; bridge-ul îl decodifică
și păstrează exact octeții primiți de la CNAS. Nu îl reconstruiește dintr-un șablon.
`result.treatment` conține `refID`, `state` (`confirmed`, `interrupted` sau
`justification`) și `document_source: "cnas"`. Metadatele nu înlocuiesc PDF-ul.
Orice instanță configurată oferă aceste metode API; recuperarea unui `call.id`
folosește instanța care l-a executat. `getJustificationTreatmentForm` poate cere
originalul direct de la CNAS, cu identitatea furnizorului corespunzător.

WiseMED salvează referința, starea, identificatorii apelului și originalul PDF.
Butonul „Tipărește” deschide copia originală salvată într-un tab nou, numai pentru
starea `confirmed` și cu dovada confirmării în registru. Tipărirea nu necesită
un nou apel CNAS, card sau bridge conectat. Documentele de întrerupere rămân
accesibile separat ca documente CNAS arhivate.
