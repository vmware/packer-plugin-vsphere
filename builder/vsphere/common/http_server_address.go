// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"errors"
	"fmt"
	"log"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
)

// errHTTPPortNotInState means the HTTP server step did not record a port.
var errHTTPPortNotInState = errors.New("error retrieving 'http_port' from state")

// httpServerAddress returns the address of Packer's HTTP server. The IP
// address comes from `http_bind_address`, `http_interface` or `http_ip` in the
// state, in that order; the last non-empty value wins. A port of zero or less
// means the HTTP server is not running, and the returned IP is empty.
func httpServerAddress(state multistep.StateBag) (string, int, error) {
	port, ok := state.Get("http_port").(int)
	if !ok {
		return "", 0, errHTTPPortNotInState
	}
	if port <= 0 {
		return "", port, nil
	}

	var ip string
	keys := []string{"http_bind_address", "http_interface", "http_ip"}
	for _, stateKey := range keys {
		value, ok := state.Get(stateKey).(string)
		if !ok || value == "" {
			continue
		}

		switch stateKey {
		case "http_bind_address":
			ip = value
			log.Printf("Using IP address %s from %s.", ip, stateKey)
		case "http_interface":
			var err error
			ip, err = hostIP(value)
			if err != nil {
				return "", port, fmt.Errorf("error using interface %s: %s", value, err)
			}
			log.Printf("Using IP address %s from %s %s.", ip, stateKey, value)
		case "http_ip":
			if err := ValidateHTTPAddress(value); err != nil {
				return "", port, fmt.Errorf("error using IP address %s: %s", value, err)
			}
			ip = value
			log.Printf("Using IP address %s from %s.", ip, stateKey)
		}
	}

	if ip == "" {
		return "", port, errors.New("error determining IP address")
	}
	return ip, port, nil
}
