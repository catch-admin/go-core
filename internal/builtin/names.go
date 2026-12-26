// Package builtin names the commands and migrations reserved by CatchAdmin.
package builtin

const (
	InstallCommand       = "catch:install"
	InstallPluginCommand = "catch:plugin:install"
	ListPluginsCommand   = "catch:plugin:list"
	EnablePluginCommand  = "catch:plugin:enable"
	DisablePluginCommand = "catch:plugin:disable"

	InstallationMigration = "0001_01_01_000000_catchadmin_installation"
	PluginStateMigration  = "0001_01_01_000003_create_catchadmin_plugins_table"
)
