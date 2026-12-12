// Command networkconfig is the downloadable OpenTools network/DNS plugin.
package main

import (
	"github.com/cn-maul/OpenTools/sdk/tool/pluginproto"
	"github.com/cn-maul/opentool-kit/tools/networkconfig"
)

func main() {
	pluginproto.Serve(networkconfig.New())
}
