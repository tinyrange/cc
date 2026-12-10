// Package fdt builds portable flattened device tree blobs.
package fdt

import "j5.nz/cc/internal/fdt"

type Node = fdt.Node
type Property = fdt.Property

// Build encodes the root and its descendants as a version 17 flattened device tree.
func Build(root Node) ([]byte, error) {
	return fdt.Build(root)
}
