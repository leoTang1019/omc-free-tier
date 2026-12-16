package main

import "github.com/omc-community/omc-free-tier/internal/opencodezen"

func init() {
	opencodezen.Init(opencodezen.HostBridge{
		RPC:     hostRPC,
		AuthDir: knownAuthDir,
		StoreID: pluginStoreID,
	})
}
