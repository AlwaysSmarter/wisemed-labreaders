# Endocrinologie CAS și prescripții — 20.12.2026

**Stare: implementare și regresii locale efectuate; verificarea clinică și emiterea reală cap-coadă nu sunt finalizate.**

Codul PHP este modificat în `/Users/raduichim/www/git/wisemed`, pe `main`, fără commit. Documentația CNAS și testele siui-bridge sunt din `wisemed-labreaders`, tot pe `main`. Modificările preexistente au fost păstrate.

## Implementat

- Subtip persistent: **1 normală** implicit, **2 cost volum**, **3 cost volum rezultat**. Tipul intern `PE` este mapat în XML la `E`/`EV`/`ER`.
- Migrarea `utils/db_changes/update_037_2026_12_20_prescription_subtypes.php` este inclusă în `update_all.php`. Coloana a fost adăugată în baza de dezvoltare; EV/ER istorice își păstrează sensul.
- Medicamentul este recitit din SIUI Data la salvare, cu identitate exactă medicament/listă/categorie/PNS. Marcajele nu sunt acceptate pe încredere din browser. Câmpurile relevante sunt reverificate la emitere.
- Diagnosticul trebuie să existe în ICD10 CNAS; se verifică restricțiile explicite `hgIcd10` și CV/CVR. Filtrul opțional de căutare după diagnostic nu este tratat drept condiție obligatorie: nomenclatorul poate să nu conțină legătura.
- Maximum șapte medicamente la salvare și emitere. Scrierile și ștergerile folosesc tranzacția controllerului și blocarea rândurilor înaintea verificării stării.
- Avertizări pentru comisie, specialist, CV/CVR, lege specială și stupefiante/psihotrope. Pentru comisie se cer numărul, data validă și codul de diagnostic. Marcajul `S` înseamnă specialist, nu comisie.
- Rețetele validate online nu mai pot fi modificate local. Emiterea electronică nouă cere un calup cu proveniență CNAS.
- Butonul **„Emite online: semnează și validează CNAS”** execută semnarea, apoi validarea prin integrarea existentă. Clickurile duplicate împart operația în curs; eșecul semnării oprește secvența. Refuzul CNAS nu marchează documentul acceptat. Backendul cere semnătura persistată pentru datele curente.
- Schemele terapeutice pot fi filtrate prin categoria G introdusă explicit și verificată în nomenclator, inclusiv când categoria opțională lipsește din înregistrarea diagnosticului.

## Verificarea exemplului EPCLUSA

SIUI Data CLIN, versiunea din 08.12.2026, a confirmat W64754001 — EPCLUSA 400mg/100mg, C1/G4, `contractCv=R`, `needApproval=S`, `isSpecial=false`, `isNarcotic=0`. Schema G4 este `J05AP.26-G4-E`, tip formular `J05AP`.

Selecția exactă W64754001/C1/G4/diagnostic580 trece validarea server după remediere. Schema este găsită prin categoria G4 explicită. Diagnosticul 580 nu conține `diseaseCategory` în datele consultate. Nu s-au copiat datele pacientului din imagine.

`isSpecial` nu dovedește necesitatea unui formular terapeutic: exemplul are valoarea false. Nu a fost inventată o regulă medicală pornind de la această bifă sau de la asemănarea denumirilor.

## Teste

- 20 de scripturi PHP/JavaScript selectate au trecut: prezentări CAS, salvarea selecției, vizibilitatea câmpurilor, diagnostice și medicamente, calupuri, sursa/registrul/transportul validării, XML și răspuns PE, formulare terapeutice și interfața eCard. Testele afectate de ultima corecție a diagnosticului au fost rulate din nou și au trecut.
- Grupul JavaScript eCard/documente/avertizări: **84 teste trecute**, inclusiv ordine semnare-validare, click duplicat, semnare eșuată și acceptare/refuz CNAS.
- Model PHP real cu date sintetice și limite externe simulate: XML verificat XSD, semnătura curentă, respingerea semnăturii vechi, șapte medicamente acceptate și opt respinse.
- Migrarea MySQL, pe tabele temporare locale conexiunii: valori implicite, EV/ER și repetabilitate — trecut.
- Din `readersv3`: `go test ./modules/siui -run 'Test(Prescription|CompletePrescription|NewPrescription|NullablePrescription)' -count=1` — trecut; include barcode, PDF, rute, calupuri și deduplicare. Nu reprezintă o emitere reală CNAS.
- Verificare sintactică a celor 23 de fișiere PHP/JS modificate la acel moment, plus reverificarea ultimei modificări; `git diff --check` trecut.
- GUI în Chrome, sesiune Ichim Radu: Endocrinologie, medic Văduva Alice - Roxana, CAS, CAS-DJ-CLIN; selectarea tuturor celor **15 prezentări** disponibile, NEAPLICABIL dezactivat pe CAS, câmpuri condiționale și selectarea celor **trei subtipuri** de rețetă.

GUI a verificat selecția și afișarea, **nu salvarea și finalizarea unei fișe pentru fiecare prezentare**. Nu a fost salvat un pacient sau document medical de test și nu a fost transmisă o rețetă la CNAS.

## Rămas nefinalizat

1. **Card/PIAS indisponibil:** browserul raportează „Terminalul PIAS 28 nu apare în lista WSM a browserului”. Pentru proba reală sunt necesare terminalul disponibil, cardul și o fișă de test identificată: alocare din calup → salvare medicamente → semnare → acceptare CNAS → PDF/barcode → nemodificabilitate. Acceptarea reală și tipărirea finală nu sunt confirmate.
2. **Formular obligatoriu per medicament:** există selecția formularului confirmat, controlul pacientului/perioadei și avertizările, dar nu este implementată determinarea exhaustivă a obligativității formularului și a corespondenței exacte DCI/schemă. Sunt necesare reguli explicite de protocol, distincte de `isSpecial` și de simpla categorie G. Validarea existentă a referinței nu garantează singură corespondența DCI.
3. **Stupefiante/psihotrope:** sunt marcate și blocate la emiterea PE obișnuite. Circuitul complet al formularelor speciale securizate, tabelului legal și câmpurilor specifice nu este implementat. Marcajul SIUI singur nu a fost interpretat drept tabel legal.
4. **Fișa endocrinologică integrală:** rămâne proba GUI pe date de test a introducerii, serviciilor, documentelor și finalizării fiecărui scenariu CAS. Selectabilitatea unui tip de prezentare nu dovedește decontabilitatea tuturor serviciilor pentru acel tip.

Revizuirea automată de siguranță a respins un click de emitere pe un document nesalvat, cu terminalul deconectat. Acțiunea nu a fost repetată sau ocolită; secvența a fost testată cu transport simulat.
