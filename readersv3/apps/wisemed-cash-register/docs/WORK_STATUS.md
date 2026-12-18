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
