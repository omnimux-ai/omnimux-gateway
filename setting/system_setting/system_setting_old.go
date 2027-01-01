package system_setting

var ServerAddress = "http://localhost:3000"
var TaskPublicAddress = ""

// ConsoleAddress is the web console origin that serves browser-facing
// authorization pages such as the device login page (/cli/login). Empty falls
// back to ServerAddress; deployments whose API edge does not serve the console
// set it to the console origin.
var ConsoleAddress = ""
var WorkerUrl = ""
var WorkerValidKey = ""
var WorkerAllowHttpImageRequestEnabled = false

func EnableWorker() bool {
	return WorkerUrl != ""
}
