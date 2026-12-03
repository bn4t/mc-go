package main

import (
	"bufio"
	"errors"
	"io"
	"log"

	"mc-go/internal/server"
)

func readConsole(s *server.Server, input io.Reader, shutdown func()) {
	reader := bufio.NewReader(input)
	for {
		line, err := reader.ReadString('\n')
		if len(line) != 0 {
			lines, stop := s.RunConsoleCommand(line)
			for _, message := range lines {
				log.Print(message)
			}
			if stop {
				shutdown()
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("read console: %v", err)
			}
			return
		}
	}
}
