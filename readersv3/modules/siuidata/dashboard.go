package siuidata

import _ "embed"

//go:embed dashboard.html
var dashboard string

//go:embed settings.html
var settingsPage string

//go:embed versions.html
var versionsPage string

//go:embed debug.html
var debugPage string

//go:embed clients.html
var clientsPage string

//go:embed explorer.html
var explorerPage string

//go:embed diagnosis.html
var diagnosisPage string
