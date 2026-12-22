package executor

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
)

type Request struct {
	Command     string            `json:"command"`
	Description string            `json:"description"`
	Env         map[string]string `json:"env"`
	Stdin       string            `json:"stdin"`
	Session     string            `json:"session"`
}

type Response struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

func DecodeRequest(data []byte) (Request, error) {
	var req Request
	if err := json.Unmarshal(data, &req, json.RejectUnknownMembers(true)); err != nil {
		return Request{}, fmt.Errorf("invalid request: %w", err)
	}
	if strings.TrimSpace(req.Command) == "" {
		return Request{}, errors.New("invalid request: the command is blank")
	}
	return req, nil
}

func DecodeResponse(data []byte) (Response, error) {
	var raw struct {
		ExitCode *int    `json:"exitCode"`
		Stdout   *string `json:"stdout"`
		Stderr   *string `json:"stderr"`
	}
	if err := json.Unmarshal(data, &raw, json.RejectUnknownMembers(true)); err != nil {
		return Response{}, fmt.Errorf("invalid response: %w", err)
	}
	if raw.ExitCode == nil || raw.Stdout == nil || raw.Stderr == nil {
		return Response{}, errors.New(`invalid response: want {"exitCode","stdout","stderr"}`)
	}
	if *raw.ExitCode < 0 || *raw.ExitCode > 255 {
		return Response{}, fmt.Errorf("invalid response: exit code %d is not in 0-255", *raw.ExitCode)
	}
	return Response{*raw.ExitCode, *raw.Stdout, *raw.Stderr}, nil
}
