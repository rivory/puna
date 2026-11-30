package puna

// Role of a chat message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one turn of a conversation.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// System returns a system message.
func System(content string) Message { return Message{RoleSystem, content} }

// User returns a user message.
func User(content string) Message { return Message{RoleUser, content} }

// Assistant returns an assistant message.
func Assistant(content string) Message { return Message{RoleAssistant, content} }
