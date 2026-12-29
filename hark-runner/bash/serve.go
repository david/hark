package bash

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"time"
)

func Serve(stdin io.Reader, stdout io.Writer, limit int64, spillDir string, timeout time.Duration) error {
	input, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	req, err := DecodeRequest(input)
	if err != nil {
		return err
	}
	response, err := Exec(req, limit, spillDir, timeout)
	if err != nil {
		return err
	}
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "%s\n", data)
	return err
}
