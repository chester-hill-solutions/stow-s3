//go:build !cgo || !(darwin || linux)

package storage_test

import "testing"

// extraBackendFactories is empty unless the blood build tag is set.
func extraBackendFactories(*testing.T) []storeFactory { return nil }
