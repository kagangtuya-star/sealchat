package utils

import "fmt"

type QoSConfig struct {
	Enabled                 bool    `json:"enabled" yaml:"enabled"`
	BandwidthMbps           int     `json:"bandwidthMbps" yaml:"bandwidthMbps"`
	HTTPRatio               float64 `json:"-" yaml:"httpRatio"`
	AssetRatio              float64 `json:"-" yaml:"assetRatio"`
	AssetConcurrency        int     `json:"-" yaml:"assetConcurrency"`
	AssetConcurrencyPerUser int     `json:"-" yaml:"assetConcurrencyPerUser"`
	APIConcurrency          int     `json:"-" yaml:"apiConcurrency"`
	FrameworkConcurrency    int     `json:"-" yaml:"frameworkConcurrency"`
}

func DefaultQoSConfig() QoSConfig {
	return QoSConfig{
		BandwidthMbps: 10, HTTPRatio: 0.8, AssetRatio: 0.6,
		AssetConcurrency: 12, AssetConcurrencyPerUser: 3,
		APIConcurrency: 32, FrameworkConcurrency: 16,
	}
}

func (q QoSConfig) Validate() error {
	if q.BandwidthMbps < 1 || q.BandwidthMbps > 100000 {
		return fmt.Errorf("qos.bandwidthMbps 必须在 1 到 100000 之间")
	}
	if !(q.AssetRatio >= 0.01 && q.AssetRatio < q.HTTPRatio && q.HTTPRatio < 1) {
		return fmt.Errorf("qos 配置必须满足 0.01 <= assetRatio < httpRatio < 1")
	}
	for _, n := range []int{q.AssetConcurrency, q.AssetConcurrencyPerUser, q.APIConcurrency, q.FrameworkConcurrency} {
		if n < 1 || n > 10000 {
			return fmt.Errorf("qos 并发上限必须在 1 到 10000 之间")
		}
	}
	return nil
}
