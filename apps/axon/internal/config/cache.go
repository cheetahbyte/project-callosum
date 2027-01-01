// Package config loads Axon settings, session state, and Soma model catalogs.
package config

import somaconfig "github.com/cheetahbyte/soma/pkg/config"

// Catalog is a cached provider model catalog.
type Catalog = somaconfig.Catalog

// LoadCatalog reads the cached model catalog for a provider.
func LoadCatalog(root, provider string) (Catalog, bool) {
	return somaconfig.LoadCatalog(root, provider)
}

// SaveCatalog writes the model catalog for a provider to the cache.
func SaveCatalog(root, provider string, c Catalog) error {
	return somaconfig.SaveCatalog(root, provider, c)
}
