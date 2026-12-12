// Command laninventory is the downloadable OpenTools LAN address scanner.
package main

import (
	"github.com/cn-maul/OpenTools/sdk/tool/pluginproto"
	"github.com/cn-maul/opentool-kit/tools/laninventory"
)

func main() {
	pluginproto.Serve(laninventory.New())
}
