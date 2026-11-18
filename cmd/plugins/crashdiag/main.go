// Command crashdiag is the downloadable OpenTools crash diagnostics plugin.
package main

import (
	"github.com/cn-maul/OpenTools/pkg/tool/pluginproto"
	"github.com/cn-maul/opentool-kit/tools/crashdiag"
)

func main() {
	pluginproto.Serve(crashdiag.New())
}
