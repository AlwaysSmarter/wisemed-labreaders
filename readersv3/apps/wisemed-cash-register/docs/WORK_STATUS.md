# Implementare WiseMed Cash Register

Cerințe: utilitar comun, case multiple, COM independent, TVA citit din Datecs RO, WSM/API și Debug cu trimitere, stare, retry/recover, anulare bon deschis. Fără licențiere după serie. Daisy ulterior.

Surse implementate în modules/cashregister și apps/wisemed-cash-register. API asincron cu jurnal SQLite, deduplicare și checkpointuri; niciun număr fiscal atribuit local. Recuperarea confirmă seria și contoarele casei; ambiguitățile rămân explicite.

Verificări până acum: teste Go/race cashregister, integrare HTTP/WSM, login utilitar, runner, localhttp, wisemedapi, releasectl trecute. Fuzz parser: ~200.000 intrări fără panică. Compilare macOS arm64 și Windows amd64 reușită în staging. Nu există verificare pe casă fizică.

Utilizatorul a cerut livrare exclusiv surse prin Git; fără executabile/pachete generate. Auditul indexului confirmă zero executabile compilate adăugate și zero modificări în SDK-urile furnizorilor. Buildurile proprii au fost scoase din index, păstrate pe disc și ignorate. Binarele de verificare sunt în afara repository-ului. Livrarea se face prin Git, distribuția prin Update Server.

Validare finală: `go test ./...` trecut direct în repository; `go test -race ./modules/cashregister` trecut; verificare Chrome headless a configurării, testului serial simulat, salvării, recuperării/anulării operațiilor WSM și layoutului mobil trecută. Testul comun WSS exclude acum și WiseMED Monitor, care este intenționat un utilitar local fără WSM.

API-ul nou nu este compatibil direct cu rutele legacy /printtags, /printctags și /printmulttags. Acestea nu au fost implementate ca adaptor; integrarea nouă folosește API-ul documentat și WSM.
