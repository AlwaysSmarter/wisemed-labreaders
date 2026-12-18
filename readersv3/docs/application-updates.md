# Actualizări automate și manuale

Toate aplicațiile construite cu runnerul readersv3, WiseMED Monitor și Update
Server folosesc același coordonator de actualizare în proces. Nu este necesar un
cron extern sau o sarcină Windows pentru verificările periodice.

## Program

- Verificare la minutele 00, 15, 30 și 45, între **19:00 inclusiv și 07:00 exclusiv**,
  după ora locală a sistemului care rulează aplicația. Ultima verificare este 06:45.
- Dacă aplicația pornește în acest interval, verifică și imediat după pornire.
  Pornirea interfeței nu așteaptă răspunsul update-serverului.
- Dacă serverul oferă o versiune mai nouă pe canalul configurat, aplicația descarcă
  pachetul, verifică SHA-256 și pornește instalarea. Se aplică și versiunilor care
  nu sunt marcate obligatorii. Nu se instalează versiuni egale sau mai vechi.
- Dacă descărcarea trece de 07:00, instalarea automată se amână. În următorul
  interval se verifică din nou ultima versiune disponibilă.
- `modules.app-updates.enabled: false` dezactivează verificarea automată.
  `auto_download: false` păstrează verificarea, dar dezactivează descărcarea și
  instalarea automată. Valorile configurate explicit sunt păstrate.
- Orarul folosește ceasul sistemului, inclusiv trecerile la/de la ora de vară;
  un calculator oprit nu efectuează verificări și nu se trezește automat.

## Interfața Update

Intrarea **Update** este înainte de **Ajutor** în meniul principal comun și în
meniurile proprii Monitor/Update Server. WiseMED AI are și link din meniul său.
Pagina arată versiunea instalată, ultima versiune oferită, ultima/următoarea
verificare, explicația stării, procentul și octeții descărcați, precum și notele
versiunii. La instalare anunță repornirea și încearcă reconectarea.

- **Verifică acum** verifică serverul fără descărcare sau instalare.
- **Actualizează acum** verifică din nou ultima versiune, descarcă, verifică și
  instalează. Funcționează și ziua, inclusiv când automatizarea este dezactivată.
- Comenzile cer sesiune de administrator. Monitorul folosește tokenul său local,
  iar Update Server folosește rolurile de administrator configurate pentru el.
- O singură operațiune poate rula la un moment dat. Un al doilea click sau un
  declanșator programat nu creează o a doua descărcare/instalare.
- Un checksum absent/invalid sau diferit oprește instalarea. Actualizarea în
  aplicație acceptă arhivele ZIP native publicate pentru OS/arhitectura curente.

API comun: `GET /api/app-update/status` este doar citire, inclusiv cu `refresh=1`.
`POST /api/app-update/action` acceptă `{"action":"check"}` sau
`{"action":"install"}` și răspunde 202; cererea concurentă răspunde 409.
Pagina comună este `/update`. Monitorul păstrează protecția Host/token/Origin a
interfeței locale; după repornire redeschideți pagina din tray deoarece portul și
tokenul local se schimbă.

## Serviciu și rulare independentă

- **Windows SCM/WinSW:** instalatorul independent existent oprește serviciul,
  așteaptă terminarea procesului, copiază pachetul și repornește serviciul prin SCM.
  Nu lansează o a doua instanță independentă în locul serviciului.
- **Linux systemd:** unitatea este identificată din cgroup și PID; un serviciu
  temporar independent pornit prin `systemd-run` oprește și repornește unitatea
  instalată. Sunt păstrate și unitățile `--user`.
- **macOS launchd:** jobul este identificat după PID; un job separat oprește
  serviciul și îl reîncarcă din plist-ul instalat în LaunchDaemons/LaunchAgents.
- **Independent:** procesul curent se închide după lansarea updaterului; acesta
  așteaptă terminarea procesului și relansează aplicația cu configurația și
  opțiunile de rulare păstrate, inclusiv `-headless-child`.

Contul aplicației trebuie să poată scrie în directorul instalării și să aibă
permisiunile managerului de servicii pentru actualizarea unui serviciu. Dacă
acestea lipsesc, operația raportează eroare; nu solicită elevare interactivă.
Configurația locală activă nu este înlocuită de cea inclusă într-un pachet.

În containere (`WISEMED_CONTAINER=1`) se verifică versiunea, dar imaginea se
înlocuiește prin mecanismul de pe gazdă; updaterul nativ nu modifică containerul.
Monitorul folosește cheia dedicată `modules.app-updates.api_key`. Celelalte
aplicații folosesc cheia WiseMED existentă. Erorile și instalările se înregistrează
și prin jurnalizarea comună de update.

Referință systemd pentru procesele independente de serviciul actualizat:
https://www.freedesktop.org/software/systemd/man/latest/systemd-run.html

## Verificare înainte de distribuție

Testele locale acoperă orarul (inclusiv DST), politica automată/manuală,
serializarea cererilor, anularea HTTP la oprire, integritatea pachetului,
autorizarea API și progresul UI. Instalați un pachet de test pe o mașină Windows
cu SCM/WinSW și pe platformele Unix utilizate pentru a verifica în mediul real
oprirea, copierea, permisiunile, repornirea și păstrarea configurației.

### Cash Register: actualizare la pornire

`wisemed-cash-register` poate instala actualizarea la pornire indiferent de oră,
cu `enabled` și `auto_download` active. Verificările periodice păstrează intervalul
19:00–07:00. Evenimentele update sunt scrise și în logul runtime al aplicației.
