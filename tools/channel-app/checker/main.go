// Command checker is the development/CI Goja compatibility check for Channel
// App backends. It compiles backend/worker.js with the same locked Goja and
// pkg/channelapp executor SealChat uses, runs module initialization and
// prints the registrations. With -cases it also runs shared contract cases
// against channelapp.MemoryHost so the Node adapter can be compared with the
// production executor. It is not a production sidecar and opens no network.
//
//	go run ./tools/channel-app/checker dist/backend/worker.js
//	go run ./tools/channel-app/checker -cases cases.json dist/backend/worker.js
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"sync"
	"time"

	"sealchat/pkg/channelapp"
	"sealchat/utils"
)

type caseInvocation struct {
	Kind      channelapp.ExecutionKind `json:"kind"`
	Target    channelapp.Target        `json:"target"`
	UserID    string                   `json:"userId"`
	ChannelID string                   `json:"channelId"`
	Lease     string                   `json:"lease"`
	Input     json.RawMessage          `json:"input"`
}

type caseStep struct {
	ID        string          `json:"id"`
	Invoke    *caseInvocation `json:"invoke"`
	Parallel  []caseStep      `json:"parallel"`
	StaggerMs int             `json:"staggerMs"`
	Revoke    string          `json:"revoke"`
	SleepMs   int             `json:"sleepMs"`
}

type caseFile struct {
	Instance channelapp.InstanceInfo `json:"instance"`
	Limits   json.RawMessage         `json:"limits"`
	Host     struct {
		Config       map[string]any    `json:"config"`
		Secrets      map[string]string `json:"secrets"`
		Capabilities []string          `json:"capabilities"`
	} `json:"host"`
	Steps []caseStep `json:"steps"`
}

type stepResult struct {
	ID      string          `json:"id"`
	OK      bool            `json:"ok"`
	Value   json.RawMessage `json:"value,omitempty"`
	Code    string          `json:"code,omitempty"`
	Details any             `json:"details,omitempty"`
}

type report struct {
	OK            bool                      `json:"ok"`
	Error         *channelapp.Error         `json:"error,omitempty"`
	Registrations *channelapp.Registrations `json:"registrations,omitempty"`
	Results       []stepResult              `json:"results,omitempty"`
	Messages      []map[string]string       `json:"messages,omitempty"`
	Events        []channelapp.MemoryEvent  `json:"events,omitempty"`
	Frames        []channelapp.MemoryFrame  `json:"frames,omitempty"`
}

func main() {
	casesPath := flag.String("cases", "", "JSON contract cases to run against the memory host")
	limitsPath := flag.String("limits", "", "JSON channelApp deployment limits (same numeric keys as config.yaml)")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: checker [-cases cases.json] backend/worker.js")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	out, ok := run(flag.Arg(0), *casesPath, *limitsPath)
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(out)
	if !ok {
		os.Exit(1)
	}
}

func fail(err error) (report, bool) {
	return report{OK: false, Error: channelapp.AsError(err)}, false
}

func run(workerPath, casesPath, limitsPath string) (report, bool) {
	source, err := os.ReadFile(workerPath)
	if err != nil {
		return fail(channelapp.NewError(channelapp.CodeInvalidParams, "cannot read %s", workerPath))
	}
	limits := channelapp.DefaultLimits()
	if limitsPath != "" {
		data, err := os.ReadFile(limitsPath)
		if err != nil {
			return fail(err)
		}
		limits, err = parseLimits(data)
		if err != nil {
			return fail(err)
		}
	}
	var cases caseFile
	if casesPath != "" {
		data, err := os.ReadFile(casesPath)
		if err != nil {
			return fail(channelapp.NewError(channelapp.CodeInvalidParams, "cannot read %s", casesPath))
		}
		if err := json.Unmarshal(data, &cases); err != nil {
			return fail(channelapp.NewError(channelapp.CodeInvalidParams, "invalid cases: %v", err))
		}
		if len(cases.Limits) > 0 && limitsPath == "" {
			limits, err = parseLimits(cases.Limits)
			if err != nil {
				return fail(err)
			}
		}
	}
	program, err := channelapp.Compile("backend/worker.js", source, limits)
	if err != nil {
		return fail(err)
	}
	registrations, err := channelapp.Validate(program, limits)
	if err != nil {
		return fail(err)
	}
	if casesPath == "" {
		return report{OK: true, Registrations: &registrations}, true
	}

	host := channelapp.NewMemoryHost()
	if cases.Host.Config != nil {
		host.Config = cases.Host.Config
	}
	if cases.Host.Secrets != nil {
		host.Secrets = cases.Host.Secrets
	}
	if cases.Host.Capabilities != nil {
		host.Capabilities = map[string]bool{}
		for _, capability := range cases.Host.Capabilities {
			host.Capabilities[capability] = true
		}
	}
	runtime, err := channelapp.New(program, host, cases.Instance, limits)
	if err != nil {
		return fail(err)
	}
	defer runtime.Close(nil)
	out := report{OK: true, Registrations: &registrations, Results: []stepResult{}}
	for _, step := range cases.Steps {
		out.Results = append(out.Results, runStep(runtime, host, step)...)
	}
	for _, message := range host.MessagesSnapshot() {
		item := map[string]string{"userId": message.UserID, "channelId": message.ChannelID, "text": message.Text}
		if message.ICMode != "" {
			item["icMode"] = message.ICMode
		}
		out.Messages = append(out.Messages, item)
	}
	out.Events = append(out.Events, host.Events...)
	out.Frames = append(out.Frames, host.Frames...)
	return out, true
}

// Reuse deployment normalization and unit conversion, including fallback for
// malformed individual values; the checker never loads the server config file.
func parseLimits(data []byte) (channelapp.Limits, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return channelapp.Limits{}, err
	}
	if nested, ok := raw["channelApp"]; ok {
		if err := json.Unmarshal(nested, &raw); err != nil {
			return channelapp.Limits{}, err
		}
	}
	var cfg utils.ChannelAppConfig
	value := reflect.ValueOf(&cfg).Elem()
	for i := 0; i < value.NumField(); i++ {
		if field := value.Field(i); field.Kind() == reflect.Int {
			var number int
			if err := json.Unmarshal(raw[value.Type().Field(i).Tag.Get("yaml")], &number); err == nil {
				field.SetInt(int64(number))
			}
		}
	}
	return cfg.RuntimeLimits(), nil
}

func runStep(runtime *channelapp.Runtime, host *channelapp.MemoryHost, step caseStep) []stepResult {
	switch {
	case step.Revoke != "":
		host.RevokeLease(step.Revoke)
	case step.SleepMs > 0:
		time.Sleep(time.Duration(step.SleepMs) * time.Millisecond)
	case step.Invoke != nil:
		return []stepResult{invoke(runtime, step.ID, step.Invoke)}
	case len(step.Parallel) > 0:
		// Invocations start in order, staggered so each reaches the runtime
		// before the next; results are reported in step order.
		results := make([]stepResult, len(step.Parallel))
		var wg sync.WaitGroup
		for index, item := range step.Parallel {
			if item.Invoke == nil {
				continue
			}
			wg.Add(1)
			go func(index int, item caseStep) {
				defer wg.Done()
				results[index] = invoke(runtime, item.ID, item.Invoke)
			}(index, item)
			if step.StaggerMs > 0 {
				time.Sleep(time.Duration(step.StaggerMs) * time.Millisecond)
			}
		}
		wg.Wait()
		return results
	}
	return nil
}

func invoke(runtime *channelapp.Runtime, id string, item *caseInvocation) stepResult {
	value, err := runtime.Invoke(context.Background(), channelapp.Invocation{
		Kind: item.Kind, Target: item.Target, UserID: item.UserID, ChannelID: item.ChannelID, Lease: item.Lease, Input: item.Input,
	})
	if err != nil {
		typed := channelapp.AsError(err)
		return stepResult{ID: id, Code: typed.Code, Details: typed.Details}
	}
	return stepResult{ID: id, OK: true, Value: value}
}
