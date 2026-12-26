package in

import "github.com/gofiber/fiber/v2"

// ManifestHandler says to the Midaz Console how to show this plugin.
type ManifestHandler struct{ PluginHost string }

// GetManifest returns the PluginManifestEntity for the Midaz Console.
func (h *ManifestHandler) GetManifest(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"name":        "plugin-openfinance",
		"title":       "Open Finance Sync",
		"description": "Automated bank statement mirroring and double-entry ledger reconciliation",
		"version":     "1.0.0",
		"route":       "/openfinance",
		"entry":       h.PluginHost + "/remoteEntry.js",
		"healthcheck": "/health",
		"host":        h.PluginHost,
		"icon":        "Landmark",
		"enabled":     true,
		"author":      "Midaz Community",
	})
}
