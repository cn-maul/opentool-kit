// Command govdoc is the downloadable OpenTools 公文格式规范化 plugin.
package main

import (
	"github.com/cn-maul/OpenTools/pkg/tool/pluginproto"
	"github.com/cn-maul/opentool-kit/tools/govdoc"
)

func main() {
	pluginproto.Serve(govdoc.New())
}
