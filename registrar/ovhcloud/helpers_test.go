package ovhcloud

import "github.com/domainhaven/domainhaven/registrar"

// Kurznamen für das, was registrar beiden Clients vorgibt.
const (
	baseBackoff = registrar.BaseBackoff
	maxRetries  = registrar.MaxRetries
)

var sleep = registrar.Sleep
