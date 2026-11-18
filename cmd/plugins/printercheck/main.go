// Command printercheck is the downloadable OpenTools printer inspection plugin.
package main

import (
	"github.com/cn-maul/OpenTools/pkg/tool/pluginproto"
	"github.com/cn-maul/opentool-kit/tools/printercheck"
)

func main() {
	pluginproto.Serve(printercheck.New())
}
