package main

import (
	"fmt"
	"log"

	"yapnesia/config"
)

func main() {
	outputPath := ".env.example"
	if err := config.GenerateEnvExample(outputPath); err != nil {
		log.Fatalf("Failed to generate .env.example: %v", err)
	}
	fmt.Printf("Successfully generated %s\n", outputPath)
}
