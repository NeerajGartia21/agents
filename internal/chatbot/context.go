package chatbot

import (
	"sync"

	"inference/internal/sdk"
)

// ContextStore keeps the short conversational context per session in memory.
// Only the last few turns are kept so prompts stay small; full history lives in
// the ingestion database and is reloaded on resume.
type ContextStore struct {
	mu          sync.Mutex
	maxMessages int
	store       map[string][]sdk.Message
}

func NewContextStore(maxTurns int) *ContextStore {
	return &ContextStore{
		maxMessages: maxTurns * 2, // a turn = user + assistant
		store:       map[string][]sdk.Message{},
	}
}

func (c *ContextStore) Has(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.store[sessionID]
	return ok
}

func (c *ContextStore) Get(sessionID string) []sdk.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	src := c.store[sessionID]
	out := make([]sdk.Message, len(src))
	copy(out, src)
	return out
}

func (c *ContextStore) Append(sessionID, role, content string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	msgs := append(c.store[sessionID], sdk.Message{Role: role, Content: content})
	if len(msgs) > c.maxMessages {
		msgs = msgs[len(msgs)-c.maxMessages:]
	}
	c.store[sessionID] = msgs
}

func (c *ContextStore) Set(sessionID string, messages []sdk.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(messages) > c.maxMessages {
		messages = messages[len(messages)-c.maxMessages:]
	}
	c.store[sessionID] = messages
}

func (c *ContextStore) Drop(sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.store, sessionID)
}
