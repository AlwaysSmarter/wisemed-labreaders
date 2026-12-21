# PDF rețetă din șablonul SABLON_PE

`POST /api/siui/prescription/pdf` generează un PDF A4 landscape cu două exemplare identice și câte un DataMatrix ECC200. Endpointul folosește autentificarea existentă a bridge-ului (sesiune locală sau JWT). Este disponibil pe orice instanță cu Chrome/Chromium instalat; opțional se configurează `CHROME_PATH`.

## Cerere

Content-Type: `application/json`. Câmpuri:

| Câmp | Sursă / regulă |
| --- | --- |
| `barcode_xml` | XML complet `P`, validat cu `PEBarcode.xsd`. Același XML furnizează valorile tipărite și conținutul DataMatrix. |
| `provider_name` | Denumirea unității, obligatorie. |
| `provider_address` | Adresa completă a unității, obligatorie. |
| `physician_name` | Numele medicului, obligatoriu; parafa se citește din XML. |
| `drug_names` | Opțional: denumiri pentru afișare, în ordinea medicamentelor din XML. Numărul trebuie să corespundă exact. În lipsă se afișează AS / C / PF din XML. |
| `format` | Opțional, numai `pdf` (implicit). |
| `registration` | Opțional: `{ "number": "...", "date": "..." }`, provenite din fluxul CNAS existent. |
| `signature` | Opțional: `{ "signer": "...", "serial": "...", "issued_at": "...", "issuer": "..." }`, datele certificatului din fluxul existent. |

Dacă se transmite `registration` sau `signature`, toate câmpurile obiectului respectiv sunt obligatorii. Rendererul nu inventează date lipsă și nu afișează o înregistrare ori un certificat când nu au fost furnizate.

```sh
curl --fail-with-body \
  -H "Authorization: Bearer $SIUI_TOKEN" \
  -H 'Content-Type: application/json' \
  --data-binary @prescription.json \
  http://127.0.0.1:PORT/api/siui/prescription/pdf \
  --output prescription.pdf
```

Răspuns: `application/pdf`, `Content-Disposition: inline; filename="prescription.pdf"`, `Cache-Control: no-store`. Apelantul poate deschide PDF-ul într-un tab nou.

Endpointul doar tipărește. Nu rezervă serie/număr, nu semnează, nu validează online și nu transmite rețeta la CNAS. Metadatele de înregistrare/semnare sunt afișate ca date primite, fără a declara că rendererul a verificat semnătura.

## Validări și mapare

- 1–7 medicamente, poziții `D.CN` consecutive de la 1. `D.D`, `D.Q` și `D.TD` sunt obligatorii pentru tipărire.
- Seria, numărul, data, CID-ul, diagnosticele, dozele, cantitățile, procentele și listele provin din XML. `drug_names` nu modifică XML-ul sau codul de bare.
- Sursele numerice PD.S urmează CommonReportingTypesPE.xsd (0/5 MF, 1 ambulatoriu, 2 spital, restul altele). Tipurile D.DT: 0 Ac, 1 Sa, 2 Cr, 3 Pr.
- În coloana diagnostic se tipărește ICD10 (sau CIM10 dacă ICD10 lipsește), urmat de categoria D.DO. Ambele coduri rămân în XML-ul DataMatrix.
- `D.IC=0` se afișează C (continuare), `D.IC=1` I (inițiere). Câmpul gol rămâne gol. Procentul `D.LP` nu se deduce din lista compensată.
- `PD.PP`/`PD.PE`: telefon/email medic; `PD.MR`: registru; `PD.BD`: data nașterii; `PD.N`/`PD.NA`: PNS. Codurile PersonState CNAS (SAL, COASIG, PENS, GRAV etc.) au checkbox dedicat; un cod nerecunoscut se păstrează la „Alte categorii”, fără conversii numerice presupuse.
- CID-ul ocupă maximum cele 20 de căsuțe ale șablonului.
- Textul este escapăt pentru HTML. Ajustarea dimensiunii fontului are limită; depășirea spațiului produce 422, nu un PDF cu valori tăiate. Justificările mai lungi folosesc zona liberă de sub semnătura medicului.
- Capacitatea DataMatrix este verificată. ZIP-ul conține exact XML-ul primit; nu este trunchiat sau înlocuit cu alt format.
- Limită comună de două randări simultane cu preview-ul existent și timeout de 45 secunde. Erori: 400 date invalide, 401 neautentificat, 405 metodă greșită, 422 randare/încadrare imposibilă, 429 ocupat, 503 renderer indisponibil.

## Șablon și mentenanță

Sursa este `SABLON_PE.pdf` furnizat de utilizator. PDF-ul are rotație 90° și o structură AcroForm fără câmpuri utilizabile. Scriptul de pregătire normalizează rotația, elimină zonele variabile și exportă un fundal SVG vectorial încorporat în binar. Nu este necesar fișierul de pe calculatorul dezvoltatorului la execuție. PDF-ul exemplu cu datele pacientului nu este copiat în repository.

`modules/siui/assets/prescription/template.json` documentează hash-ul sursei și coordonatele. Fundalul păstrează structura celor două exemplare; corpul tabelului este adaptat la șapte rânduri egale în același spațiu. În rest, pozițiile se raportează direct la șablon.

Regenerare numai la schimbarea șablonului:

```sh
python -m pip install pymupdf==1.28.2
python scripts/prepare-prescription-template.py /cale/SABLON_PE.pdf
```

Testele nu folosesc date reale:

```sh
go test ./modules/siui -run 'TestPrescriptionTemplate|TestPrescriptionPDFEndpointGuards'
CNAS_RENDER_PDF_TEST=1 CHROME_PATH=/cale/chrome \
  CNAS_PRESCRIPTION_PDF_OUTPUT=/tmp/prescription-pdf \
  go test ./modules/siui -run '^TestPrescriptionTemplatePDFRender$' -count=1 -v
```

Testul integrat generează variante cu 1 și 7 medicamente. Când `pdftoppm` este disponibil, citește ambele DataMatrix din PDF-ul randat la 300 dpi, dezarhivează conținutul și verifică egalitatea exactă cu XML-ul cererii. Testează și respingerea textului prea lung.
