package mcp

func newServer(workspace string) *Server {
	server, err := NewServer(workspace)
	if err != nil {
		return nil
	}
	return server
}
