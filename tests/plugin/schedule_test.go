package plugin_test

import (
	"context"
	"encoding/json"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
)

func TestTaskHandlerCatalog(t *testing.T) {
	orders := entry("orders")
	handler := plugin.TaskHandler{Title: "Close orders", Run: func(context.Context, json.RawMessage) error { return nil }}
	orders.Plugin.ScheduleHandlers = map[string]plugin.TaskHandler{"daily.close": handler}
	catalog, err := plugin.NewCatalog(orders)
	if err != nil {
		t.Fatal(err)
	}
	delete(orders.Plugin.ScheduleHandlers, "daily.close")
	got := catalog.TaskHandlers([]string{"orders"})
	if got["orders.daily.close"] != handler.Title || len(catalog.TaskHandlers(nil)) != 0 {
		t.Fatalf("task handlers = %v", got)
	}
	owner, h, ok := catalog.TaskHandler("orders.daily.close")
	if !ok || owner != "orders" || h.Run == nil {
		t.Fatal("handler lookup failed")
	}

	for _, tc := range []struct {
		name    string
		handler plugin.TaskHandler
	}{
		{"bad key", handler},
		{"close", plugin.TaskHandler{Title: handler.Title}},
		{"close", plugin.TaskHandler{Run: handler.Run}},
	} {
		orders.Plugin.ScheduleHandlers = map[string]plugin.TaskHandler{tc.name: tc.handler}
		if _, err := plugin.NewCatalog(orders); err == nil {
			t.Errorf("accepted invalid handler %q", tc.name)
		}
	}
}
