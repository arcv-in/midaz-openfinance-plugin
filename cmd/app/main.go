// Command app runs the Open Finance plugin: it connects bank accounts and brings their statements to Midaz.
package main

import (
	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
)

func main() {
	libCommons.InitLocalEnvConfig()
	bootstrap.InitServers().Run()
}
