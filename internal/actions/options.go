package actions

// EncryptionMethodOptions returns the available Shadowsocks encryption methods.
func EncryptionMethodOptions() []SelectOption {
	return []SelectOption{
		{
			Label:       "AES-256-GCM",
			Value:       "aes-256-gcm",
			Recommended: true,
		},
		{
			Label: "ChaCha20-IETF-Poly1305",
			Value: "chacha20-ietf-poly1305",
		},
		{
			Label: "AES-128-GCM",
			Value: "aes-128-gcm",
		},
	}
}

// OperatingModeOptions returns the available operating mode options.
func OperatingModeOptions() []SelectOption {
	return []SelectOption{
		{
			Label: "Single-tunnel",
			Value: "single",
		},
		{
			Label: "Multi-tunnel",
			Value: "multi",
		},
	}
}
