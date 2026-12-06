package outbox

import "os"

func hostname() (string, error) { return os.Hostname() }
