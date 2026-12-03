# Diagnostic semnare batch — 2026-12-03

Instrumentarea păstrează traseul SDK și protecțiile împotriva relansării.
Raportul `jobs/{id}/report` are `timing`, afișat implicit în Debug. Etapele
folosesc ceas monoton în procesul care le execută; timpii hostului nu se scad din
ceasul workerului. UTC este folosit pentru corelare, alături de job, încercare SDK,
SDK, host session, command sequence și index numeric al elementului (zero-based).
Nu se adaugă textul semnat, semnătura, PIN, token sau identitatea pacientului.

Worker: timpul de coadă (pentru joburi acceptate în procesul curent), obținere host
nou/reutilizat, open/resume, sign round-trip, persistare rezultat. Host: metode
SDK, apeluri wrapper, inițializare card/autentificare și polling cititor 100 ms,
maximum 5 s. Etapele pot fi imbricate; totalurile lor nu se adună pentru a calcula
durata jobului. Round-trip include transportul și tratarea evenimentelor existente.

`input_observations` numără cereri de input browser și semnale de editare
pe cititor observate, nu garantează numărul verificărilor interne. Apăsarea OK pe
cititor nu este expusă. `card_initialization_wait_and_authentication` poate include
atât așteptarea utilizatorului cât și verificarea PIN. Intervalele de la
`StareAutentificareSchimbata` folosesc primirea semnalului în worker; sunt repere
observate, nu măsurători ale apăsării OK. Un semnal offline singur nu dovedește
reușita operației; consultați rezultatul final.

Contorul UM include apelurile observabile de obținere token, nu toate pachetele
sau retry-urile interne din DLL. Etapele interne APDU și rețeaua SDK rămân opace.
CNAS wrapper primește câte un element, nu un batch: ambii timpi per element sunt
măsurați la limite reale. Mediană/maxim se referă la round-trip-urile de semnare
(inclusiv apelurile eșuate); numărul de elemente reușite include numai rezultate
persistate. Pe eșec se livrează sumarul parțial.

Telemetria este acumulată în memorie și salvată la final, fără tranzacții SQL noi
per metodă/element. Rezumatul există la nivel 1; la nivel >=5, `timing_details`
în raportul complet păstrează primele 1000 măsurători, grupate în loturi de 50;
`details_dropped` indică limitarea. Crash-ul procesului poate pierde măsurătorile
nefinalizate; rapoartele vechi nu pot avea timpi reconstruiți retrospectiv.

## Analiza DLL-urilor din pachetul local

Decompilate cu ILSpy, fără recompilarea codului vendor:

- `Cnas.Ceas.SmartCard.Novensys.dll`: SHA256
  `36e12ae523dfd81523b73f981c14b5da6dd534f193a0a99db03b402c56c1609d`.
- `Ceas.eCard.SDK.dll`: AssemblyVersion 2.0.0.4, SHA256
  `ceeedba57dfcbb96639095e9abcb935674ae4054b0e462064a01bdc092b40ce4`.
  Identic în directoarele `2.0.0.4` și `cnas-wrapper-1.0.0.0`.

`NovensysSmartCardContext.ComputeHash` ia un lock, reutilizează sesiunea prin
`GetSesiuneCard()` și apelează `sesiuneCard.ComputeHash(buffer)`. Nu adaugă o
citire de certificat înainte și după. `GetSesiuneCard()` creează sesiune când
lipsește sau când este furnizat explicit un service URI.

`SesiuneCard.ComputeHash` verifică terminalul/înrolarea, validitatea și activarea
cardului; autentifică numai când starea este neautentificat/autentificare eșuată,
apoi apelează `TerminalManager.SemneazaDate`.

`SemneazaDate` face `SelectMF`, `SetAllCerts`, `MSERestore01`, construiește
atributele CMS, execută PSOHash și (pentru cardul CEAS) PSOComputeDigitalSignature,
apoi construiește CMS. `SetAllCerts -> SetOneCert -> GetCertificateFromCard`
apelază SelectFile și ReadBinary: certificatele se citesc în interiorul semnării.
În schimb, `CitesteCertificate()` are fast path: când `Certificat != null`,
returnează OK din cache. Cele două verificări suplimentare ECardHost nu înseamnă
neapărat două citiri fizice. Nu există un Sleep fix de 3 secunde în metodele
ComputeHash/SemneazaDate analizate. Timpii interni de transport necesită măsurare.

Concluzia privește aceste DLL-uri, nu orice versiune a aplicației desktop CNAS.
Hash-urile instalate pe WS2 trebuie comparate înainte de extrapolare.

## Confirmare WS2 / PIAS-PARA

Auditul read-only din chatul „Control deploymentul aplicației” a confirmat pe WS2
aceleași hash-uri SDK și wrapper ca mai sus în `C:\Program Files (x86)\CNAS\PIAS-PARA`.
`Cnas.Ceas.SmartCard.dll` are SHA256
`53d04e4018f8cdd73d2150f320923a71188d451e1063ef6b4e021cf803225aee`.
Decompilarea locală a acestei componente confirmă:
`AbstractSmartcardContext.GetCardHash` citește A1/C1 prin ReadData, verifică CID-ul,
construiește textul serviciului și apelează ComputeHash. `ServiceReadData` are cache
activ implicit pentru câmpurile cached; citirea fizică și CitesteCertificate se
execută doar când nu poate răspunde din cache. Aceasta este o diferență față de
apelul nostru direct al metodei protejate ComputeHash, care primește textul gata
pregătit. Controllerul PIAS-PARA a fost identificat prin IL pe WS2, însă bucla
batch completă nu este încă verificată. Transferul celor opt binare de audit către
Mac a fost blocat de politica de rețea a sesiunii WS2; nu s-au modificat binare CNAS.

## SDK 2.0.0.4: CNAS signing flow

The direct 2.0.0.4 adapter reuses the signing identity within the same card generation. Every request still validates its expected identity. Card removal/insertion changes the generation; a disconnected reader or absent card rejects signing. Session reuse remains controlled by the existing keep-session setting and contract/session matching.

Per-item continuity checks use reader/card state and generation, without additional CitesteCertificate calls. ComputeHash retains the vendor terminal/card/authentication checks and internal certificate reads. The returned CMS content and signer are still verified against the certificate pinned when the card was identified. Initial preparation and resumed-job certificate checks remain. Other SDK versions and the CNAS wrapper retain their prior certificate checks.

This removes redundant host calls; it does not establish a measured speedup. Hardware timing after deployment is required. Existing signatures are not silently skipped: the WiseMED explicit signing API continues processing requested items; CNAS form-level unchanged-field handling is not an equivalent API contract.

## Internal SDK intervals (2.0.0.4)

`timing_stage` methods prefixed `sdk_internal_interval.` measure signing-thread elapsed time between fixed vendor console markers: sdk_validation, select_and_certificates, certificate_selection, security_environment, hash_on_card, digital_signature_on_card, cms_assembly. They are intervals, not isolated method profilers: vendor logging overhead and boundary work are included. RO_EID uses a different path and may not produce digital_signature_on_card. Missing markers leave time in the preceding interval; do not infer zero cost from an absent stage.

Raw vendor strings are neither retained nor forwarded. Only constant stage names and durations are emitted; other threads and logs outside a signing call are ignored. Vendor file logging remains disabled. No SDK binary, card/APDU sequence, signature algorithm or authentication check is changed.

## Opt-in cached certificate signing experiment

Settings offers “Semnare rapidă — reutilizează certificatul cardului de sănătate”. The saved `fast_signing` flag defaults to false and controls the internal `request.reuse_signing_certificate` value for every compatible job. Only signing with the audited direct SDK SHA256 ceeedba57dfcbb96639095e9abcb935674ae4054b0e462064a01bdc092b40ce4, EHC health card and insured certificate is accepted. Other paths fail explicitly, without fallback signing.

After normal identity/certificate preparation, each item repeats the vendor enrollment, card-valid, card-active, blocked-card and conditional authentication checks. It calls vendor SelectMF, MSERestore01, GetSignedAttributes, PSOHash, PSOComputeDigitalSignature, APDU result validation, BuildSignerInfo (SHA256/RSA) and BuildSignedData. SetAllCerts is omitted; the pinned certificate is reused only while generation/card/reader continuity is valid and the certificate is in its validity period. Final CMS text/signature/signer verification remains unchanged. Errors are never retried automatically. Vendor DLLs are unmodified.

Timing stages `cached_certificate.*` measure the selected vendor calls; `cached_certificate.total` is comparable to the standard ComputeHash duration. Standard console-marker intervals are disabled for the cached path to avoid misleading labels. This changes host orchestration of private vendor methods and remains an opt-in hardware experiment, not a proven speedup or confirmed CNAS implementation. Physical EHC testing with identical payloads is required before enabling it in WiseMED requests.

## Persistent fast signing setting

`settings.fast_signing` (default false) is now authoritative. Enable “Semnare rapidă — reutilizează certificatul cardului de sănătate” in Settings and save. Applies immediately to subsequent compatible signing jobs, including WSM/WiseMED and Debug. No per-request checkbox is needed; a legacy request flag cannot enable the feature when the saved setting is off. Other SDKs and MAI use the standard path; the host still rejects unsupported health-card models or an unverified 2.0.0.4 binary. Settings cannot change during queued/running jobs.

The optimized path uses vendor SHA256/RSA signing and CMS construction helpers, with identical input bytes. Every result is decoded with SignedCms, checked for exact content, and cryptographically verified against the pinned certificate before success. CMS remains decodable; signatures are not guaranteed byte-identical across invocations (e.g. signed attributes). The WS2 26-item test completed without signature errors. PIAS business acceptance is a separate validation not established by that local test.
