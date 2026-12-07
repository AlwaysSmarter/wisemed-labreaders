# Șabloane CNAS în HTML, fără Crystal la execuție

Cele 22 de fișiere RPT furnizate sunt reconstruite din definițiile obiectelor, nu desenate din memorie. Catalogul portabil păstrează coordonatele în twips (1/1440 inch), dimensiunile personalizate ale paginii, fonturile, textele, câmpurile, formulele, secțiunile ascunse și cele două subrapoarte. Fonturile utilizate sunt încorporate WOFF2 în document; nu se încarcă fonturi, biblioteci sau imagini externe. HTML-ul se deschide direct într-un browser, fără server.

## Livrare

`outputs/cnas-html-20261207/index.html` este galeria. Fiecare dintre cele 22 de HTML-uri este autonom: conține definiția, fonturile, evaluatorul expresiilor și rendererul. Implicit afișează formularul gol; `?sample=1` afișează date sintetice. Fișierele `.fixture.json` descriu acele date. PDF-urile și PNG-urile sunt generate din HTML, nu din Crystal. Sunt incluse toate paginile, nu numai prima. Variantele `.static.html` sunt HTML/CSS deja formatat, fără JavaScript; `.sample.static.html` conține aceleași date sintetice. Fișierele HTML principale rămân șabloanele dinamice pentru integrare.

Opt surse conțin exclusiv câmpuri pentru hârtie pretipărită: DefaultClnMedicalNoteReport, cele cinci DefaultLab*MedicalNoteReport, DefaultPrescriptionReport și DefaultSickLeaveReport. Fără date, acestea sunt pagini albe, exact fiindcă RPT-ul nu conține fundalul formularului. Fundaluri inexistente nu au fost inventate. Celelalte 14 conțin și textele/grafica formularului.

DefaultPrescriptionReport are secțiunea de medicamente suprimată în RPT. Conversia păstrează această setare. Nu este înlocuită cu un formular electronic inventat și nu dovedește finalizarea rețetei electronice normative din cererea inițială. Imaginile de cod de bare din celelalte surse sunt câmpuri de date, de regulă DummyTable.Image; primesc numai PNG/JPEG încorporat, nu URL-uri.

## Integrare WiseMED PHP

Biblioteca locală: `libs/cnas/CnasHtmlReports.php`, fără apel SIUI-BRIDGE sau alt serviciu pentru HTML:

```php
require_once _path_dir.'/libs/cnas/CnasHtmlReports.php';
$html = CnasHtmlReports::render('DefaultWLClnMedicalNoteReport', [
    'MedicalNote.PERSON_LAST_NAME' => 'PACIENT TEST',
    'MedicalNote.PERSON_FIRST_NAME' => 'EXEMPLU',
    // Restul câmpurilor poartă numele originale Table.Field.
], ['strict' => true]);
```

Pentru formular gol: `render($id, [], ['blank' => true])`. Pentru detalii: `['rows' => [...]]`; fiecare rând suprascrie câmpurile de bază. Datele pot fi fie chei `Table.Field`, fie obiecte `Table => [Field => value]` (la combinarea bazei cu rânduri se recomandă chei plate). Pentru subrapoarte: `subreports => ['InitialEvalReport' => ['data' => [...], 'rows' => [...]]]`. Se păstrează filtrul EVAL_TYPE și legătura cu ID-ul planului. În mod strict, orice câmp utilizat dar neprezentat explicit produce eroare; null explicit este diferit de câmp absent.

Rendererul semnalizează `window.printReady === true` numai după formatare și încărcarea fonturilor/imaginilor. La eroare, golește paginile și setează `window.printError`. Nu semnează, nu alocă numere și nu trimite date la CNAS. Maparea fiecărui document din tabelele WiseMED spre cheile RPT este responsabilitatea constructorului documentului; nu am înlocuit automat toate fluxurile de emitere din aplicație.

## Endpointuri SIUI-BRIDGE

- `GET /api/siui/reports`: catalogul celor 22 de identificatori.
- `POST /api/siui/reports/{identificator}`: `{ "data": {...}, "rows": [...], "subreports": {...}, "blank": false, "strict": true, "format": "html" }`.
- `format`: html (implicit), json (HTML + metadate), pdf.

Endpointurile folosesc autentificarea existentă. Identificatorul este verificat în catalog, nu folosit drept cale de fișier. Datele sunt escapate JSON/HTML și introduse în DOM ca text. Formulele sunt parsate; nu se folosește eval. Se refuză imagini externe, tipuri nevalide și mai mult de 1.000 de rânduri. Exportul PDF server-side folosește Chrome/Chromium, nu Crystal. HTML-ul autonom nu necesită acest serviciu: browserul utilizatorului îl poate tipări.

## Reconstrucție reproductibilă

Uneltele Java din `tools/cnas-crystal-preview/CrystalExtract.java` și `CrystalReference.java` sunt folosite exclusiv la migrare/verificare, în afara runtime-ului livrat. Nu sunt necesare pentru utilizare. RPT-urile originale nu sunt modificate. Catalogul include SHA-256 pentru fiecare sursă.

```sh
python3 tools/cnas-html/build_templates.py --definitions tmp/cnas-html/definitions --rpt /cale/Reports
# Numai la reconstruirea pachetului de fonturi: fontTools + brotli, fonturi locale cu drept de încorporare.
python3 tools/cnas-html/build_fonts.py
python3 tools/cnas-html/build_html.py
python3 tools/cnas-html/sync_wisemed.py --wisemed /cale/wisemed
node tools/cnas-html/test_formulas.cjs
node tools/cnas-html/test_browser.cjs
node tools/cnas-html/render_previews.cjs
CNAS_SAMPLE=1 node tools/cnas-html/render_previews.cjs
python3 tools/cnas-html/compare_pdf.py
```

Playwright este doar un instrument de test/export. `CNAS_PLAYWRIGHT` poate indica modulul instalat și `CHROME_PATH` browserul. Fonturile extrase local pentru documente au permisiunea tehnică de încorporare editabilă (OS/2 fsType 0x8); uneltele refuză fonturile marcate cu restricția de încorporare.

## Ce verifică rezultatele și ce nu

Au fost parsate 1.642 de expresii din surse. Testele acoperă selecții, valori null, date, numere, biți, indexări, filtre de subraport, rânduri multiple, antete repetate, lipsa încărcărilor externe și injecția HTML. Există teste PHP pentru toate cele 22 de documente și teste Go pentru catalog, autentificare, HTML și PDF prin endpoint.

Comparația automată folosește exporturi Crystal cu aceeași fixtură și măsoară paginarea și repere textuale unice. `comparison.json` păstrează diferențele, nu le ascunde. Coincidența numărului de pagini nu înseamnă identitate pixel cu pixel. Exportul Java de referință substituie unele fonturi (inclusiv Consolas), pierde unele diacritice și nu reproduce toate variantele bold/italic. HTML-ul păstrează fonturile și diacriticele din definiția RPT. Chromium rotunjește dimensiunile MediaBox PDF la fracțiuni de punct. De aceea nu declar o certificare juridică sau o egalitate de raster 100%; documentele sunt o conversie nativă verificabilă a surselor furnizate. La tipărire se folosește 100%, fără adaptare la pagină și fără antet/subsol adăugat de browser.

Nu s-a făcut deployment și nu s-au modificat baze de date.
