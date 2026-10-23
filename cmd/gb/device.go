package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"gitea-builder/internal/auth"
)

// deviceLogin показывает код Zitadel и сохраняет локальную CLI-сессию после подтверждения.
func deviceLogin() error {
	response, err := request("POST", "/auth/zitadel/device", map[string]string{}, false)
	if err != nil {
		return err
	}
	var authorization auth.DeviceAuthorization
	err = json.NewDecoder(response.Body).Decode(&authorization)
	response.Body.Close()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Откройте %s и подтвердите код %s\n", authorization.VerificationURI, authorization.UserCode)
	deadline := time.Now().Add(time.Duration(authorization.ExpiresIn) * time.Second)
	interval := authorization.Interval
	for time.Now().Before(deadline) {
		time.Sleep(time.Duration(interval) * time.Second)
		if !time.Now().Before(deadline) {
			break
		}
		response, err = request("POST", "/auth/zitadel/token", map[string]string{"flow_id": authorization.FlowID}, false)
		if err != nil {
			return err
		}
		var result struct {
			auth.Tokens
			Interval int `json:"interval"`
		}
		err = json.NewDecoder(response.Body).Decode(&result)
		response.Body.Close()
		if err != nil {
			return err
		}
		if result.Access != "" {
			sess.Access = result.Access
			for _, cookie := range response.Cookies() {
				if cookie.Name == "gb_refresh" {
					sess.Refresh = cookie.Value
				}
			}
			sess.URL = cli.URL
			if err := save(); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "Logged in")
			return nil
		}
		if result.Interval > interval {
			interval = result.Interval
		}
	}
	return errors.New("device authorization expired; start again")
}
