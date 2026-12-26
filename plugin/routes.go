package plugin

import (
	"fmt"
	"iter"
	"path"
	"regexp"
	"strings"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

var routeName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*(\.[a-zA-Z][a-zA-Z0-9_-]*)*$`)

func (c *Catalog) registerRoutes(m Manifest, register func(*routing.Router)) error {
	if register == nil {
		return nil
	}
	router := routing.New()
	register(router)
	for _, route := range router.Routes() {
		if !routeName.MatchString(route.Name) {
			return fmt.Errorf("invalid route name %q for %s", route.Name, route.URI)
		}
		if path.Clean(route.URI) != route.URI || strings.ContainsAny(strings.ReplaceAll(route.URI, "?}", "}"), "?#%\\") {
			return fmt.Errorf("route %q has an invalid path %q", route.Name, route.URI)
		}
		if err := claim(c.routes, "route", route.Name, m.ID); err != nil {
			return err
		}
		for _, name := range route.Middleware {
			c.routesByMiddleware[name] = append(c.routesByMiddleware[name], route.Name)
		}
		if c.permissions[route.Name] != "" {
			if err := m.checkPermission(route.Name, c.permissions); err != nil {
				return err
			}
		}
	}
	_, err := router.Handler()
	return err
}

// RoutesWithMiddleware yields route names and their declaring plugins, including inactive plugins.
func (c *Catalog) RoutesWithMiddleware(m web.Middleware) iter.Seq2[string, string] {
	names := c.routesByMiddleware[web.Stack{m}.Names()[0]]
	return func(yield func(name, provider string) bool) {
		for _, name := range names {
			if !yield(name, c.routes[name]) {
				return
			}
		}
	}
}
