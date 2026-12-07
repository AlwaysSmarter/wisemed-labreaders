# Preview-uri Crystal CNAS

Runtime testat: SAP Crystal Reports for Eclipse / Java SP32, Java 17, macOS ARM64.
Sursă oficială: https://pages.community.sap.com/topics/crystal-reports
Pachet runtime: https://origin-az.softwaredownloads.sap.com/public/file/0020000000018922026

JAR-urile proprietare nu sunt incluse în repository. Pachetul descărcat și licența sunt păstrate local în `tmp/cnas-audit-20261207/crystal-java/`.

```sh
javac -cp '/cale/runtime/lib/*' CrystalProbe.java
java -Djava.awt.headless=true -cp '/cale/runtime/lib/*:.' CrystalProbe /cale/sablon.rpt /cale/preview.pdf
pdftoppm -f 1 -singlefile -scale-to 1500 -png /cale/preview.pdf /cale/preview
```

Instrumentul înlocuiește sursele de date principale și subrapoartele cu CachedRowSet sintetice. Nu deschide conexiuni la bazele CNAS. Valorile sunt artificiale (zero-uri, 1, data 2026-12-07); ele nu sunt date clinice valide. Folosește DOUBLE pentru câmpuri Crystal xsd:long: maparea JDBC BIGINT este interpretată drept string de acest runtime și strică formulele numerice.

Rapoartele pretipărite conțin doar pozițiile datelor, nu și fundalul tipografic. `DefaultPrescriptionReport.rpt` este de acest fel și nu reprezintă un șablon complet de prescripție electronică/DataMatrix. Unele diacritice se redau ca `?` prin acest runtime/fonturile disponibile; exportul Java nu este certificat ca identic cu exportul Windows. Fișierele originale nu sunt modificate. În audit sunt exportate 22/22 rapoarte; PNG-ul fiecărui raport reprezintă prima pagină, PDF-ul conține toate paginile.

Inventarul static al atributelor XSD (inclusiv tipurile moștenite) se regenerează astfel:

```sh
python3 tools/cnas-crystal-preview/build_inventory.py --wisemed /cale/repo/wisemed
```

Referințele la cod sunt mențiuni pentru audit, nu dovadă de completitudine a mapării. Raportul narativ explică incertitudinile și ramurile neimplementate.
