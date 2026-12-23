package web

// PortHolder returns a short name for the process listening on a TCP port,
// such as "python (PID 1234)", or an empty string when it cannot be found.
func PortHolder(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	return portHolder(port)
}
