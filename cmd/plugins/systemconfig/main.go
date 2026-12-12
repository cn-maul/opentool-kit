// Command systemconfig is the downloadable OpenTools system inventory plugin.
package main

import (
	"github.com/cn-maul/OpenTools/sdk/tool/pluginproto"
	"github.com/cn-maul/opentool-kit/tools/systemconfig"
)

func main() {
	pluginproto.Serve(systemconfig.New())
}
