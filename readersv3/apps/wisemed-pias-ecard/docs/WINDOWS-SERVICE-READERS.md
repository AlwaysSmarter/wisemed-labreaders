# Cititoarele de carduri în serviciul Windows

Monitorizarea Go (`modules/ecard/presence_windows.go`) și enumerarea hostului C#
(`deployments/host/ECardHost.cs`, `ConnectedReaders`) folosesc ambele
`SCardEstablishContext(SCARD_SCOPE_SYSTEM)`, valoarea 2. Lista este cerută prin
`SCardListReadersW`, fără filtrare după grupul unui utilizator. Enumerarea nu
folosește magazinul de certificate `CurrentUser` și nu necesită schimbarea
identității serviciului pentru cititoarele USB locale.

Acest lucru nu confirmă funcționarea fiecărui driver sau SDK sub LocalSystem.
Verificarea pe calculatorul afectat trebuie să compare lista din serviciu cu
lista din rularea interactivă, apoi să repete după deconectarea/reconectarea USB
și repornirea serviciului. Verificați serviciul Windows Smart Card (`SCardSvr`),
instalarea driverului la nivel de calculator și erorile `pcsc_context_failed` /
`pcsc_list_readers_failed`. Un cititor redirecționat prin RDP poate depinde de
sesiunea RDP; domeniul SYSTEM nu garantează accesul la dispozitivele redirecționate.

Referință: https://learn.microsoft.com/en-us/windows/win32/api/winscard/nf-winscard-scardestablishcontext
