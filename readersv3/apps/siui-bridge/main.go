package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"wisemed-labreaders/readersv3/modules/siui"

	"wisemed-labreaders/readersv3/apps/runner"
	"wisemed-labreaders/readersv3/shared/appmeta"
)

func main() {
	cfgPath := flag.String("config", "deployments/config.yaml", "Path to SIUI utility config")
	headless := flag.Bool("headless", false, "Run as a background service/daemon and return the shell prompt")
	headlessChild := flag.Bool("headless-child", false, "Internal flag used by the background launcher")
	installService := flag.Bool("installservice", false, "Install the application as an operating system service")
	reconfigure := flag.Bool("reconfigure", false, "Choose WiseMED or certificate configuration, save and exit")
	showLog := flag.Bool("showlog", false, "Print runtime logs to console in addition to the daily log file")
	showVersion := flag.Bool("version", false, "Print application version and exit")
	listCertificates := flag.Bool("list-certificates", false, "List configured certificate profile IDs (no secrets)")
	reconfigureCertificate := flag.String("reconfigure-certificate", "", "Reconfigure one saved certificate profile and exit")
	reconfigureWiseMed := flag.Bool("reconfigure-wisemed", false, "Configure only the main WiseMED API connection and exit")
	flag.Parse()
	action, key := "", ""
	if *reconfigure {
		action = "menu"
	}
	if *listCertificates {
		action = "list"
	}
	if *reconfigureCertificate != "" {
		action = "certificate"
		key = *reconfigureCertificate
	}
	if *reconfigureWiseMed {
		action = "wisemed"
	}
	if action != "" {
		if err := siui.ConfigureProfilesCLI(*cfgPath, action, key, os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *showVersion {
		fmt.Println(appmeta.CurrentVersion())
		return
	}
	modules := []string{"local-http", "events", "wisemed-api", "wisemed-ws", "login", "help", "siui"}
	if err := runner.Run(*cfgPath, modules, runner.RunOptions{Headless: *headless, HeadlessChild: *headlessChild, InstallService: *installService, Reconfigure: *reconfigure, ShowLog: *showLog}); err != nil {
		log.Fatal(err)
	}
}
