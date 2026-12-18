# Datecs RO și recuperarea bonului

Implementarea pornește din codul autorului `old-src/datecs/fiscalservice/datecs`.
Profilul este protocolul extins: LEN și CMD cu câte patru cifre nibble+0x30,
checksum cu patru cifre, status cu opt octeți și câmpuri TAB. Nu este protocolul
vechi cu o singură cifră de comandă. Modelul și firmware-ul trebuie verificate
pe hardware. Timeouturile și erorile nu provoacă retrimiterea întregului bon.

Comenzile utilizate: 48 deschidere, 49 articol, 50 TVA active, 53 plată,
54 comentariu, 56 închidere, 60 anulare, 76 stare bon, 90 identificare.
Statusul 76 furnizează identitatea fiscală și contoarele necesare recuperării.
Numerotarea fiscală rămâne la echipament.

Surse consultate:
- Codul Go original și comentariile de protocol din `old-src/datecs`.
- [Protocol RO 29.11.2017, copie publică](https://ro.scribd.com/document/725167308/FP-Protocol-RO).
- [Documentație oficială Datecs, familie de imprimante](https://www.datecs.bg/en/downloads/pdf?id=UI_Communication_protocol_FISCAL_PRINTERS_EN.pdf).
- [Centrul Datecs România](https://www.datecs.ro/centru-suport.html).

Documentația internațională diferă între generații; nu se substituie automat
protocolului RO din sursa veche. Procentele TVA nu sunt hardcodate.

## Recuperare

Jurnalul SQLite salvează cererea și checkpointul înaintea fiecărei comenzi fiscale,
apoi confirmarea. La restart, operațiile începute devin incerte, fără replay.
După alimentarea cu hârtie, apelantul solicită `recover` / `retry` prin WSM.
Se verifică seria dispozitivului și identitatea bonului; recuperarea continuă de
la comanda neconfirmată numai dacă totalul, plata și numărul de articole permit
stabilirea executării. Articolele sau plățile deja executate nu sunt repetate.
O închidere confirmată de dispozitiv încheie operația fără emiterea altui bon.
Un comentariu cu rezultat necunoscut sau o deschidere fără identitate suficientă
nu poate fi dedusă sigur din totaluri; recuperarea raportează explicit acest caz.

În cazul anulării se verifică bonul deschis și absența plăților. După comanda 60
se recitește starea. O anulare fără confirmare nu este tratată ca reușită și nu
permite reluarea vânzării; se poate reîncerca anularea cât timp identitatea bonului
rămâne aceeași. Pentru un bon închis nu există ștergere prin acest API.

Un rezultat ambiguu nu este redenumit automat succes. Utilitarul nu resetează
casa și nu modifică baza fiscală. Dacă operatorul a intervenit manual sau casa
nu mai raportează suficiente informații, rezultatul trebuie verificat pe dispozitiv.
Limită: alte programe/operatori nu trebuie să modifice bonul în timp ce este gestionat
prin utilitar. Verificările de identitate și contoare detectează multe asemenea
schimbări, dar nu pot demonstra identitatea conținutului dintr-un total numeric.

## Profiluri de model

- DP25 RO generația 2018: 72 caractere în denumire, 42 caractere pe rând — https://www.datecs.ro/casa-de-marcat-datecs-dp25.html
- DP50 RO generația veche: 22 caractere în denumire — https://www.datecs.ro/casa-de-marcat-dp50.html

Profilurile nu se extind automat la variante MX sau firmware internațional. Limita în octeți este conservatoare, aplicată după codare. Profilul DP50 este disponibil pentru configurare, dar emiterea este refuzată înaintea oricărei comenzi fiscale; suportul protocolului vechi rămâne separat. Validarea pe hardware rămâne necesară inclusiv pentru DP25.

## Daisy Compact M RO

Sursă de protocol: PCBFDPC-v.01-ro, May 2018, document publicat de distribuitor: https://drive.google.com/file/d/1gGoql_kyGm-EgQGGDD2mho1h-osYL4vR/view
Pagina de integrare: https://www.case-de-marcat.ro/download/tutoriale-case-de-marcat/instalare-dprint-romania
Model: https://daisy-tech.ro/case-de-marcat/daisy-compact-m/

Cadrul Daisy are LEN/CMD de un octet și șase octeți de status; nu este protocolul Datecs extins. Datele comenzilor sunt separate prin virgulă sau delimitatori specifici. Driverul Go comunică direct, fără dependență de DPrint. Portul trebuie deținut exclusiv de utilitar. Modelul din identificare este cel configurat; comanda 90 nu confirmă explicit denumirea modelului. Țara RO se validează prin codul 9.

Teste automate: cadre și checksum, răspuns gol valid, citirea departamentelor și catalogului, publicare cu recitire, emitere liberă/PLU, recuperare după repornire înainte/după articol, anulare 130, închidere cu confirmare pierdută. Acceptanța fizică nu a fost efectuată.
