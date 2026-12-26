package plugin

import (
	"context"
	"fmt"

	"go.catchadmin.com/catchadmin/exceltask"
)

func (c *Catalog) registerTasks(entry Entry) error {
	id := entry.Manifest.ID
	if entry.Plugin.ExcelTaskStore != nil {
		if c.taskStoreOwner != "" {
			return fmt.Errorf("task store already provided by %q", c.taskStoreOwner)
		}
		c.taskStoreOwner = id
	}
	for action := range entry.Plugin.ExcelTasks {
		if c.routes[action] != id {
			return fmt.Errorf("task %q needs a named route in plugin %q", action, id)
		}
	}
	return nil
}

// TaskService resolves Excel actions against this host's catalog at execution time.
func (c *Catalog) TaskService(enabled Enabled) *exceltask.Service {
	return &exceltask.Service{
		Store: c.entries[c.taskStoreOwner].Plugin.ExcelTaskStore,
		Lookup: func(ctx context.Context, action string) (exceltask.Handler, error) {
			id := c.routes[action]
			handler, ok := c.entries[id].Plugin.ExcelTasks[action]
			if !ok {
				return exceltask.Handler{}, fmt.Errorf("exceltask: unknown action %q", action)
			}
			active, err := enabled(ctx, id)
			if err != nil {
				return exceltask.Handler{}, err
			}
			if !active {
				return exceltask.Handler{}, fmt.Errorf("exceltask: plugin %q is disabled", id)
			}
			return handler, nil
		},
	}
}
