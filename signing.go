package main

import (
	"errors"
	"path/filepath"
	"strings"
)

const defaultTimestamp = "https://timestamp.digicert.com"

type signingSettings struct {
	Thumbprint string `json:"thumbprint"`
	Tool       string `json:"signTool,omitempty"`
	Timestamp  string `json:"timestamp,omitempty"`
}

func (s signingSettings) timestamp() string {
	if s.Timestamp == "" {
		return defaultTimestamp
	}
	return s.Timestamp
}

func (s signingSettings) validate() error {
	if !signerPattern.MatchString(s.Thumbprint) {
		return errors.New("otisk certifikátu musí mít 40 hexadecimálních znaků")
	}
	if s.Tool != "" && (!filepath.IsAbs(s.Tool) || !safeText(s.Tool, 4096) ||
		!strings.EqualFold(filepath.Base(s.Tool), "signtool.exe")) {
		return errors.New("zadejte úplnou cestu k souboru signtool.exe")
	}
	if !safeText(s.timestamp(), 1500) || !validHTTPS(s.timestamp()) {
		return errors.New("zadejte HTTPS adresu serveru časových razítek")
	}
	return nil
}
