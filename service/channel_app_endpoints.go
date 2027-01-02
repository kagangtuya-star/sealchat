package service

import (
	"sync"

	"golang.org/x/sync/singleflight"

	"sealchat/model"
	"sealchat/pkg/channelapp"
)

type ChannelAppExternalEndpoints struct {
	REST []channelapp.RouteKey `json:"rest"`
	WS   []string              `json:"ws"`
}

func requestsExternalEndpoints(manifest ChannelAppManifest) bool {
	return manifest.Backend != nil && (stringSetContains(manifest.Backend.Capabilities, channelapp.TargetExternalREST) ||
		stringSetContains(manifest.Backend.Capabilities, channelapp.TargetExternalWS))
}

// Only immutable route metadata is shared across worlds, never grants or tokens.
var externalEndpointCache = struct {
	sync.Mutex
	items map[string]*ChannelAppExternalEndpoints
	order []string
	load  singleflight.Group
	slots chan struct{}
}{items: make(map[string]*ChannelAppExternalEndpoints), slots: make(chan struct{}, 2)}

func cacheExternalEndpoints(hash string, reg channelapp.Registrations) *ChannelAppExternalEndpoints {
	c := &externalEndpointCache
	c.Lock()
	defer c.Unlock()
	if item := c.items[hash]; item != nil {
		return item
	}
	if len(c.order) >= channelAppProgramCacheMax {
		delete(c.items, c.order[0])
		c.order = c.order[1:]
	}
	item := &ChannelAppExternalEndpoints{REST: reg.ExternalREST, WS: reg.ExternalWS}
	c.items[hash] = item
	c.order = append(c.order, hash)
	return item
}

// After a restart, rebuild from the verified archive in the validation sandbox.
// Leave failures uncached so an administrator can retry without reinstalling.
func packageExternalEndpoints(pkg *model.EmbedPackageModel, manifest ChannelAppManifest) *ChannelAppExternalEndpoints {
	c := &externalEndpointCache
	value, err, _ := c.load.Do(pkg.Hash, func() (any, error) {
		c.Lock()
		item := c.items[pkg.Hash]
		c.Unlock()
		if item != nil {
			return item, nil
		}
		c.slots <- struct{}{}
		defer func() { <-c.slots }()
		limits := ChannelAppRuntimeLimits()
		source, err := readChannelAppWorker(pkg, limits)
		if err != nil {
			return nil, err
		}
		reg, err := validateChannelAppWorkerWithLimits(source, limits)
		if err != nil {
			return nil, err
		}
		if err := checkChannelAppWorkerRegistrations(manifest, reg); err != nil {
			return nil, err
		}
		return cacheExternalEndpoints(pkg.Hash, reg), nil
	})
	if err != nil {
		return nil
	}
	item := value.(*ChannelAppExternalEndpoints)
	return &ChannelAppExternalEndpoints{
		REST: append([]channelapp.RouteKey{}, item.REST...),
		WS:   append([]string{}, item.WS...),
	}
}
