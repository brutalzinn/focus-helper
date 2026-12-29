package plugin

type Connection struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	SigningKey string `json:"signing_key"`
	AgentID    string `json:"agent_id"`
	AgentName  string `json:"agent_name"`
}
