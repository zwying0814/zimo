package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	defaultHealthcheckURL = "http://127.0.0.1:8765/api/v1/languages"
	healthcheckTimeout    = 5 * time.Second
)

func runHealthcheck(args []string) error {
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	healthcheckURL := flags.String("url", defaultHealthcheckURL, "endpoint to check")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	return checkHealth(*healthcheckURL)
}

func checkHealth(url string) error {
	client := &http.Client{Timeout: healthcheckTimeout}
	response, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		return fmt.Errorf("healthcheck: read response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("healthcheck: GET %s: %s", url, response.Status)
	}
	return nil
}
