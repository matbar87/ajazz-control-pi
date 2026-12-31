// Package modules zawiera moduły dostarczane razem z systemem.
package modules

import "embed"

//go:embed tuya sonoff sonos cast spotify weather timer calendar sinclair midea xiaomi hon
var FS embed.FS
