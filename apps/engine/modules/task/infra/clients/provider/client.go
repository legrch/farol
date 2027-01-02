package provider

import clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"

// Client makes the gate of one dispatch.
type Client struct{}

var _ clientport.ProgressRecorders = Client{}
