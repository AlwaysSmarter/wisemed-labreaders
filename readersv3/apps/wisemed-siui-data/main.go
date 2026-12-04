package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"wisemed-labreaders/readersv3/modules/siuidata"

	"wisemed-labreaders/readersv3/apps/runner"
	"wisemed-labreaders/readersv3/shared/appmeta"
)

func main() {
	cfgPath := flag.String("config", "deployments/config.yaml", "Path to SIUI data provider config")
	headless := flag.Bool("headless", false, "Run as a background service/daemon and return the shell prompt")
	headlessChild := flag.Bool("headless-child", false, "Internal flag used by the background launcher")
	installService := flag.Bool("installservice", false, "Install the application as an operating system service")
	reconfigure := flag.Bool("reconfigure", false, "Run interactive bootstrap/configuration wizard before starting")
	showLog := flag.Bool("showlog", false, "Print runtime logs to console in addition to the daily log file")
	showVersion := flag.Bool("version", false, "Print application version and exit")
	importFile := flag.String("import-file", "", "Import one XML/ZIP atomically and exit")
	importType := flag.String("import-type", "", "Category of --import-file: CLIN, PARA, SPT, SICK, MED, PHYS, PHM")
	flag.Parse()
	if *importFile != "" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		if err := siuidata.ImportFile(ctx, *cfgPath, *importFile, *importType, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *showVersion {
		fmt.Println(appmeta.CurrentVersion())
		return
	}
	modules := []string{"local-http", "events", "wisemed-api", "wisemed-ws", "login", "help", "siui-data"}
	if err := runner.Run(*cfgPath, modules, runner.RunOptions{BackgroundStartupUpdates: true, Headless: *headless, HeadlessChild: *headlessChild, InstallService: *installService, Reconfigure: *reconfigure, ShowLog: *showLog}); err != nil {
		log.Fatal(err)
	}
}
