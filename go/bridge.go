package main

import (
	"github.com/leoTang1019/omc-free-tier/internal/opencodego"
	"github.com/leoTang1019/omc-free-tier/internal/opencodezen"
)

func init() {
	opencodezen.Init(opencodezen.HostBridge{
		RPC:     hostRPC,
		AuthDir: knownAuthDir,
		StoreID: pluginStoreID,
	})
	opencodego.Init(opencodego.HostBridge{
		RPC:     hostRPC,
		AuthDir: knownAuthDir,
		StoreID: pluginStoreID,
	})
	opencodezen.EnableDirectTransport()
}
