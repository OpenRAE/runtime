package parity

// runners retains the runtime and composed command surfaces.
func runners() map[string]Runner {
	registered := map[string]Runner{
		"cli-schema registry":                cliDescription,
		"http-schema registry":               httpDescription,
		"http-trace participant episodes":    httpTrace,
		"http-trace operation provisioning":  httpTrace,
		"http-trace operation orchestration": httpTrace,
		"http-trace operation evaluation":    httpTrace,
		"cli runtime store backup":           storeRunner,
		"cli runtime store check":            storeRunner,
		"cli runtime store restore":          storeRunner,

		"cli conformance backend": commandRunner(),
	}
	for _, pattern := range controlPlanePatterns {
		registered["http "+pattern] = participantHTTPRunner(pattern)
	}

	return registered
}
