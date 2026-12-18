# Implementare WiseMed Cash Register

Cerințe: utilitar comun, case multiple, COM independent, TVA citit din Datecs RO, WSM/API și Debug cu trimitere, stare, retry/recover, anulare bon deschis. Fără licențiere după serie. Daisy ulterior.

Surse implementate în modules/cashregister și apps/wisemed-cash-register. API asincron cu jurnal SQLite, deduplicare și checkpointuri; niciun număr fiscal atribuit local. Recuperarea confirmă seria și contoarele casei; ambiguitățile rămân explicite.

Verificări până acum: teste Go/race cashregister, integrare HTTP/WSM, login utilitar, runner, localhttp, wisemedapi, releasectl trecute. Fuzz parser: ~200.000 intrări fără panică. Compilare macOS arm64 și Windows amd64 reușită în staging. Nu există verificare pe casă fizică.

Utilizatorul a cerut livrare exclusiv surse prin Git; fără executabile/pachete generate. Auditul indexului confirmă zero executabile compilate adăugate și zero modificări în SDK-urile furnizorilor. Buildurile proprii au fost scoase din index, păstrate pe disc și ignorate. Binarele de verificare sunt în afara repository-ului. Livrarea se face prin Git, distribuția prin Update Server.

Validare finală: `go test ./...` trecut direct în repository; `go test -race ./modules/cashregister` trecut; verificare Chrome headless a configurării, testului serial simulat, salvării, recuperării/anulării operațiilor WSM și layoutului mobil trecută. Testul comun WSS exclude acum și WiseMED Monitor, care este intenționat un utilitar local fără WSM.

API-ul nou nu este compatibil direct cu rutele legacy /printtags, /printctags și /printmulttags. Acestea nu au fost implementate ca adaptor; integrarea nouă folosește API-ul documentat și WSM.

## Extensia PLU și profiluri

Implementate: selector de model fără limite tehnice afișate, Fiscal Printer implicit, trunchiere implicită sau eroare; catalog PLU paginat, comparație servicii/prețuri cash furnizate în cerere, publicare cu snapshot și recitire, emitere prin comanda 58 cu prețul din casă. API și Debug folosesc aceleași acțiuni. Recuperarea PLU păstrează snapshotul și nu repetă articolul confirmat de contoare; oprește reluarea dacă produsul s-a schimbat.

Validare: suita completă `go test ./...`, teste cashregister cu race detector, WSM PLU și verificări Debug desktop/mobil trecute. Fără emitere pe hardware real. DP50 vechi are doar profilul de text, protocolul lui rămâne neimplementat. Descărcarea automată a serviciilor WiseMed nu este implementată; serviciile se furnizează în cerere. Publicarea stocului zero rămâne refuzată conform limitei din protocolul consultat.

## 2026-12-18 — configurare pe port, după modelul SIUI Bridge

- Selector de case salvate NUME / PORT COM, urmat de Refresh COM, porturile
  descoperite și Adaugă casa. Adăugarea persistă imediat un profil inactiv;
  parola operatorului este obligatorie la activare, nu la rezervarea portului.
- Setări, Debug și Istoric sunt panouri separate. Selecția din Debug și cea
  din antet indică aceeași casă. Porturile deja atribuite nu pot fi reutilizate.
- Erorile apar în antet și lângă acțiunea executată. Cauza salvării respinse
  anterior: parola goală era permisă de formular, dar respinsă de backend;
  testul UI anterior simula salvarea fără validarea backendului.
- Testul browser-flow.cjs folosește Chromium și API-ul Go real prin
  TestBrowserConfigurationPersistence; verifică adăugare, eroare de activare,
  salvare, reload, două porturi și persistența YAML/reîncărcarea configurației.
  Porturile sunt simulate; cererea Debug status este interceptată în test.
  Nu se emit bonuri și nu se declară verificare pe hardware fizic.
- Rulare: CASH_UI_NODE_PATH=<node_modules cu playwright> go test
  ./modules/cashregister -run TestBrowserConfigurationPersistence -v
  (CHROME_PATH poate indica executabilul Chromium local).

## 2026-12-18 — login blocat și versiune implicită v0.0.0

Corectată declarația trunchiată `installCashControls` din app.js comun. Eroarea
împiedica încărcarea întregului modul JavaScript, lăsând versiunea HTML implicită
și formularul fără handlerul de autentificare. Test nou pentru limita sincronizării
assetului și test Chromium al paginii complete cu API WiseMED simulat: afișează
v1.0.3, trimite credențialele și redirecționează către case după autentificare.
Testul nu validează contul sau serverul real al utilizatorului.

## 2026-12-18 — parolă opțională și diagnostic departamente Daisy

Parola nu mai este obligatorie pentru salvarea unei case active. Câmpul gol
păstrează parola existentă (dacă există); un profil nou poate rămâne fără parolă.
Nu se inventează parola 0001 la testarea conexiunii. Restricția Daisy la cifre
se aplică numai unei parole ne-goale. Casa poate respinge ulterior o operație
fiscală dacă parola necesară nu corespunde configurării fizice.

Documentul PCBFDPC-v.01-ro, comanda 131, confirmă citirea R{DeptNum}; lista
este enumerată automat folosind numărul de departamente din comanda 128.
Parserul acceptă ID-uri numerice cu zerouri inițiale și CRLF/final de linie,
păstrând validarea strictă a celor opt câmpuri și a ID-ului cerut. Pentru un
format necunoscut, eroarea include comanda, departamentul și răspunsul limitat
la 512 octeți. Formatul răspunsului casei utilizatorului nu a fost încă primit;
nu este declarată confirmarea fizică a cauzei ori a rezolvării pe acea casă.
Validare: teste cashregister, localhttp și runner, inclusiv Chromium, trecute.

Logul operatorului din 18 decembrie conține porniri până la 1.0.4, dar nu
conține răspunsul serial 131. Erorile de citire departamente sunt acum scrise
și în log. Salvarea oferă explicit „Șterge parola salvată” (`clear_password` în
cererea PUT, nepersistat); câmpul gol fără această opțiune păstrează parola
existentă. Teste HTTP verifică păstrare, ștergere și resalvare fără parolă.

## 1.0.6 — diagnostic departamente și update la pornire

Citirea departamentelor loghează trace, casă, port/model/parametri seriali,
comenzile 128/131 și citirea unității, statusul, duratele, payloadul text/hex
(limitat la 2048 octeți/câmp), câmpurile interpretate și rezultatul final.
Nu sunt logate parolele. Evenimentele de update ajung și în fișierul runtime,
nu doar în jurnalul sistemului. Meniul caselor are link direct Update.

Cash Register instalează la pornire și ziua dacă enabled și auto_download
sunt active și serverul oferă o versiune mai nouă cu pachet verificabil.
Verificările periodice păstrează intervalul nocturn; celelalte aplicații nu
își schimbă politica de instalare la pornire. Teste pentru instalarea diurnă,
opțiunile dezactivate și amânarea verificării periodice trecute.

## 1.0.7 — catalog Daisy / invalid PLU name

Parserul răspunsului 107 normalizează CRLF înainte de separarea denumirii și
elimină terminatorul final al răspunsului. Numele cu virgule rămân intacte.
Testul prin emulator verifică atât LF cât și CRLF până la parserul comun PLU.
Denumirile invalide rămân respinse, dar eroarea include codul PLU, lungimea,
textul escapate și hex (limitate la 512 octeți). Eroarea catalogului ajunge
și în logul runtime. Cauza pe hardware rămâne neconfirmată fără răspuns brut.

## 1.0.8 — formulare bonuri Debug pentru toate driverele suportate

Debug oferă bon liber (text implicit TEST, preț unitar, cantitate) și bon PLU
(cod și cantitate, fără preț inventat). Folosesc casa selectată, plata numerar,
endpointurile comune receipts/receipts-plu și validările existente ale driverelor.
Modul salvat al casei trebuie să corespundă formularului; modelele fără emitere
implementată sunt respinse explicit. Confirmarea este debifată la trimitere și
la schimbarea casei. ID-ul operației este păstrat pentru deduplicare; un buton
separat generează ID pentru un bon nou. Nicio comandă fiscală nu se execută
la simpla deschidere a paginii.
Testul Chromium verifică ambele formulare pentru Datecs DP25 și Daisy, corpul
cererilor, confirmarea și ID-urile; comenzile fiscale sunt interceptate în test.
Publicarea rămâne blocată de limita Nginx HTTP 413 pe us.wisemed.eu.
