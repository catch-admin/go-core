// Package tree builds ordered trees and checks parent relationships.
package tree

import (
	"context"
	"fmt"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

type Node[T any] struct {
	Value    T          `json:",embed"`
	Children []*Node[T] `json:"children"`
}

// Build preserves sibling order. root is the parent key of top-level rows.
// Missing ancestors, duplicate keys, and cycles are reported even in disconnected components.
func Build[T any, K comparable](rows []T, root K, id, parent func(T) K) ([]*Node[T], error) {
	nodes := make(map[K]*Node[T], len(rows))
	parents := make([]K, len(rows))
	for i, row := range rows {
		key := id(row)
		if key == root || nodes[key] != nil {
			return nil, fmt.Errorf("duplicate or reserved tree key %v", key)
		}
		nodes[key] = &Node[T]{Value: row, Children: []*Node[T]{}}
		parents[i] = parent(row)
	}

	roots := make([]*Node[T], 0)
	for i, row := range rows {
		key := id(row)
		node, p := nodes[key], parents[i]
		switch {
		case p == root:
			roots = append(roots, node)
		case nodes[p] == nil:
			return nil, fmt.Errorf("tree key %v has missing parent %v", key, p)
		default:
			nodes[p].Children = append(nodes[p].Children, node)
		}
	}

	// Each key has exactly one parent. Unreachable nodes therefore form or descend from a cycle.
	queue := slices.Clone(roots)
	for i := 0; i < len(queue); i++ {
		queue = append(queue, queue[i].Children...)
	}
	if len(queue) != len(rows) {
		return nil, fmt.Errorf("cycle in resource tree")
	}
	return roots, nil
}

// CheckAncestors follows parent_id links up to the root (0) before moving a node.
// For a new node (id == 0), only the immediate parent must exist.
func CheckAncestors[T any](ctx context.Context, id, parent int64, missing, cycle error) error {
	nodes := model.Query[T]()
	seen := map[int64]bool{id: true}
	for parent != 0 {
		if seen[parent] {
			return cycle
		}
		seen[parent] = true
		next, err := nodes.WhereEq("id", parent).Value[int64](ctx, "parent_id")
		if db.IsNotFound(err) {
			return missing
		}
		if err != nil || id == 0 {
			return err
		}
		parent = next
	}
	return nil
}
