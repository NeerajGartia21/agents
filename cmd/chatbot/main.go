// Command chatbot runs the chat API + UI host.
package main

import (
	"log"
	"net/http"
	"os"

	"inference/internal/chatbot"
	"inference/internal/util"
)

func main() {
	_ = util.LoadEnv(".env")
	port := os.Getenv("PORT")
	if port == "" {
		port = "8002"
	}
	store, err := chatbot.OpenStore()
	if err != nil {
		log.Fatalf("failed to open conversations database: %v", err)
	}
	srv := chatbot.NewServer(chatbot.LoadConfig(), store)
	log.Printf("chatbot listening on :%s", port)
	if err := http.ListenAndServe(":"+port, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}
