package main

import (
	"strconv"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/httpapi"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
)

// The router hands schaltbefehle to the source or exchange connection, so the
// dashboard's publisher must satisfy httpapi.CommandPublisher. The assertion
// lives here because httpapi imports mqttclient, which would make a cycle.
var _ httpapi.CommandPublisher = mqttclient.Router{}

// exchangeConfig returns the exchange connection for the form, or ok false
// when there is none: no section, or a form other than addon (then it logs a
// warning).
func exchangeConfig(form features.Form, cfg appconfig.Config, base mqttclient.Config, logf func(string, ...any)) (mqttclient.Config, bool, error) {
	if cfg.Exchange == nil {
		return mqttclient.Config{}, false, nil
	}
	if form != features.FormAddon {
		logf("energy-node-dashboard: exchange section ignored, only the addon form supports it (form %q)", form)
		return mqttclient.Config{}, false, nil
	}
	password, err := cfg.ExchangePassword()
	if err != nil {
		return mqttclient.Config{}, false, err
	}
	exchange := base
	exchange.Host = cfg.Exchange.Host
	exchange.Port = strconv.Itoa(cfg.Exchange.Port)
	exchange.Username = cfg.Exchange.Username
	exchange.Password = password
	exchange.ClientID = base.ClientID + "-exchange"
	exchange.DiscoveryPrefix = "homeassistant"
	// The exchange connection exposes its addresses without an origin prefix.
	exchange.AddressPrefix = ""
	return exchange, true, nil
}

// haExchangeConfig returns the connection for the exchange when the device
// source is Home Assistant: the exchange section when there is one, otherwise
// the MQTT connection of the add-on. Neither carries an origin prefix.
func haExchangeConfig(cfg appconfig.Config, mqttCfg mqttclient.Config, exchangeCfg mqttclient.Config, exchangeOK bool) mqttclient.Config {
	picked := mqttCfg
	if exchangeOK {
		picked = exchangeCfg
	}
	picked.AddressPrefix = ""
	return picked
}
