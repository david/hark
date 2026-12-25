package server

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"hark/core"
	"hark/events"
	"hark/loop"
	"hark/messages/read_messages"
	"hark/messages/send_message"
	"hark/prompt"
	"hark/runs/request_run"
	"hark/runtimes/scripted"
	"hark/sessions"
	"hark/sessions/append_client_event"
	"hark/sessions/archive_session"
	"hark/sessions/create_session"
	"hark/sessions/fork_session"
	"hark/sessions/kill_session"
	"hark/sessions/list_sessions"
	"hark/sessions/replace_context"
	"hark/sessions/request_compaction"
	"hark/sessions/show_session"
	"hark/sessions/subscribe_session"
	"hark/sessions/title_session"
	"hark/sessions/unarchive_session"
	"hark/sessions/unsubscribe_session"
)

type api struct {
	cfg        Config
	runtimes   map[events.RuntimeName]Runtime
	store      *core.EventStore
	transients *core.Transients
	windows    *core.Windows
	manager    *loop.Manager
}

func routes(cfg Config, runtimes map[events.RuntimeName]Runtime, store *core.EventStore, transients *core.Transients, windows *core.Windows, manager *loop.Manager) http.Handler {
	a := &api{cfg: cfg, runtimes: runtimes, store: store, transients: transients, windows: windows, manager: manager}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions", a.handle(a.createSession))
	mux.HandleFunc("GET /sessions", a.handle(a.listSessions))
	mux.HandleFunc("GET /sessions/{id}", a.handle(a.showSession))
	mux.HandleFunc("GET /sessions/{id}/events", a.handle(a.sessionEvents))
	mux.HandleFunc("POST /sessions/{id}/events", a.handle(a.appendClientEvent))
	mux.HandleFunc("POST /sessions/{id}/messages", a.handle(a.sendMessage))
	mux.HandleFunc("GET /sessions/{id}/messages", a.handle(a.readMessages))
	mux.HandleFunc("POST /sessions/{id}/kill", a.handle(a.killSession))
	mux.HandleFunc("POST /sessions/{id}/archive", a.handle(a.archiveSession))
	mux.HandleFunc("POST /sessions/{id}/unarchive", a.handle(a.unarchiveSession))
	mux.HandleFunc("POST /sessions/{id}/compact", a.handle(a.compactSession))
	mux.HandleFunc("GET /sessions/{id}/history", a.handle(a.sessionHistory))
	mux.HandleFunc("POST /sessions/{id}/context", a.handle(a.replaceContext))
	mux.HandleFunc("POST /sessions/{id}/fork", a.handle(a.forkSession))
	mux.HandleFunc("POST /sessions/{id}/runs", a.handle(a.requestRun))
	mux.HandleFunc("POST /sessions/{id}/title", a.handle(a.titleSession))
	mux.HandleFunc("POST /sessions/{id}/interrupt", a.handle(a.interruptSession))
	mux.HandleFunc("POST /sessions/{id}/subscribe", a.handle(a.subscribeSession))
	mux.HandleFunc("POST /sessions/{id}/unsubscribe", a.handle(a.unsubscribeSession))
	mux.HandleFunc("GET /events", a.handle(a.allEvents))
	mux.HandleFunc("GET /images/{id}", a.handle(a.showImage))
	mux.HandleFunc("GET /sessions/{id}/next-image", a.handle(a.nextImage))
	mux.HandleFunc("GET /context", a.handle(a.showContext))
	mux.HandleFunc("POST /context/files", a.handle(a.addContext))
	mux.HandleFunc("POST /skills/{name}/add", a.handle(a.addSkill))
	mux.HandleFunc("GET /version", a.handle(func(w http.ResponseWriter, _ *http.Request, _ caller) error {
		writeJSON(w, http.StatusOK, cfg.Version)
		return nil
	}))
	return mux
}

const maxBody = 8 << 20

type caller struct {
	actor   core.Actor
	client  core.ClientLabel
	spawner events.Spawner
	window  core.WindowID
}

func (a *api) handle(h func(http.ResponseWriter, *http.Request, caller) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		c, err := a.resolveCaller(r)
		if err == nil {
			err = h(w, r, c)
		}
		if err != nil {
			writeError(w, a.cfg.Log, err)
		}
	}
}

func (a *api) resolveCaller(r *http.Request) (caller, error) {
	if token := r.Header.Get("Hark-Session-Token"); token != "" {
		session, ok := a.manager.SessionFor(token)
		if !ok {
			return caller{}, httpError{http.StatusUnauthorized, errors.New("invalid HARK_SESSION_TOKEN")}
		}
		return caller{actor: session.Actor(), client: core.NoClient(), spawner: events.SpawnedBy(session)}, nil
	}
	c := caller{actor: core.UserActor(), client: core.NoClient(), spawner: events.NoSpawner()}
	var err error
	if raw := r.Header.Get("Hark-Client"); raw != "" {
		if c.client, err = core.ParseClientLabel(raw); err != nil {
			return caller{}, badRequest(err)
		}
	}
	if raw := r.Header.Get("Hark-Window"); raw != "" {
		if c.window, err = core.ParseWindowID(raw); err != nil {
			return caller{}, badRequest(err)
		}
	}
	return c, nil
}

func pathSession(r *http.Request) (events.SessionID, error) {
	id, err := events.ParseSessionID(r.PathValue("id"))
	if err != nil {
		return events.SessionID{}, badRequest(err)
	}
	return id, nil
}

type creation struct {
	Cwd      string `json:"cwd"`
	Runtime  string `json:"runtime"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	NoParent bool   `json:"noParent"`
}

type resolved struct {
	runtime events.RuntimeName
	entry   Runtime
	model   string
	effort  string
	cwd     events.Dir
}

func (a *api) resolveCreation(body creation) (resolved, error) {
	var out resolved
	var err error
	out.runtime = claudeCode
	if body.Runtime != "" {
		if out.runtime, err = events.ParseRuntimeName(body.Runtime); err != nil {
			return out, badRequest(err)
		}
	}
	entry, ok := a.runtimes[out.runtime]
	if !ok {
		return out, badRequest(fmt.Errorf("unknown runtime %q (available: %s)", out.runtime, a.runtimeNames()))
	}
	out.entry = entry
	out.model = entry.DefaultModel.String()
	if body.Model != "" {
		out.model = body.Model
	}
	out.effort = entry.DefaultEffort.String()
	if body.Effort != "" {
		out.effort = body.Effort
	}
	if body.Cwd == "" {
		body.Cwd = a.cfg.Home
	}
	if out.cwd, err = events.ParseDir(body.Cwd); err != nil {
		return out, badRequest(err)
	}
	return out, nil
}

func (a *api) renderPrompt(r resolved, loaded prompt.Loaded, spawner events.Spawner, noParent bool) (string, string, error) {
	_, hasParent := spawner.Session()
	data := prompt.Data{TopLevel: !hasParent || noParent, Runtime: r.runtime.String(), Model: r.model, Effort: r.effort, Cwd: r.cwd.String()}
	text, used, err := prompt.Render(a.cfg.SystemPromptFile, a.cfg.BasePrompt.String(), loaded, data)
	if err != nil {
		return "", "", badRequest(err)
	}
	template := "none"
	if used {
		template = a.cfg.SystemPromptFile
	}
	return text, template, nil
}

func (a *api) createSession(w http.ResponseWriter, r *http.Request, c caller) error {
	var body struct {
		creation
		SystemPrompt string `json:"systemPrompt"`
		Script       string `json:"script"`
		Title        string `json:"title"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	resolved, err := a.resolveCreation(body.creation)
	if err != nil {
		return err
	}
	if err := checkScript(resolved.runtime, body.Script); err != nil {
		return badRequest(err)
	}
	if err := checkCwd(resolved.cwd); err != nil {
		return badRequest(err)
	}
	loaded := a.resolveContext(resolved.cwd)
	text, _, err := a.renderPrompt(resolved, loaded, c.spawner, body.NoParent)
	if err != nil {
		return err
	}
	systemPrompt := prompt.Append(text, body.SystemPrompt)
	id := a.cfg.NewID().String()
	files, skills, err := loadedContext(loaded)
	if err != nil {
		return err
	}
	command, err := create_session.Parse(id, resolved.runtime.String(), resolved.model, resolved.effort, resolved.cwd.String(), systemPrompt, body.Script, body.Title, c.spawner, body.NoParent, files, skills)
	if err != nil {
		return badRequest(err)
	}
	if err := create_session.Handle(r.Context(), a.store, c.actor, c.client, command); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]string{"sessionId": id})
	return nil
}

func (a *api) forkSession(w http.ResponseWriter, r *http.Request, c caller) error {
	original, err := pathSession(r)
	if err != nil {
		return err
	}
	var body struct {
		Title string `json:"title"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	id := a.cfg.NewID().String()
	command, err := fork_session.Parse(id, original, body.Title, c.spawner)
	if err != nil {
		return badRequest(err)
	}
	point, err := fork_session.Handle(r.Context(), a.store, c.actor, c.client, command)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, struct {
		SessionID  string           `json:"sessionId"`
		ForkedFrom events.ForkPoint `json:"forkedFrom"`
	}{id, point})
	return nil
}

func checkCwd(cwd events.Dir) error {
	info, err := os.Stat(cwd.String())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("cwd %s does not exist", cwd)
	case err != nil:
		return fmt.Errorf("cwd %s: %w", cwd, errors.Unwrap(err))
	case !info.IsDir():
		return fmt.Errorf("cwd %s is not a directory", cwd)
	}
	return nil
}

func (a *api) resolveContext(cwd events.Dir) prompt.Loaded {
	loaded := prompt.Resolve(a.cfg.Home, cwd.String(), a.cfg.ContextFiles, a.cfg.ContextSkills, a.cfg.ContextCeiling)
	for _, skipped := range loaded.Skipped {
		a.cfg.Log.Warn("skipped while loading context", "path", skipped.Path, "reason", skipped.Reason)
	}
	return loaded
}

func (a *api) showContext(w http.ResponseWriter, r *http.Request, c caller) error {
	query := r.URL.Query()
	noParent, err := strconv.ParseBool(cmp.Or(query.Get("noParent"), "false"))
	if err != nil {
		return badRequest(err)
	}
	resolved, err := a.resolveCreation(creation{Cwd: query.Get("cwd"), Runtime: query.Get("runtime"), Model: query.Get("model"), Effort: query.Get("effort")})
	if err != nil {
		return err
	}
	if err := checkCwd(resolved.cwd); err != nil {
		return badRequest(err)
	}
	if _, err := events.ParseModelName(resolved.model); err != nil {
		return badRequest(err)
	}
	if _, err := events.ParseEffort(resolved.effort); err != nil {
		return badRequest(err)
	}
	if title := query.Get("title"); title != "" {
		if _, err := events.ParseSessionTitle(title); err != nil {
			return badRequest(err)
		}
	}
	loaded := a.resolveContext(resolved.cwd)
	text, template, err := a.renderPrompt(resolved, loaded, c.spawner, noParent)
	if err != nil {
		return err
	}
	response := struct {
		Cwd          events.Dir       `json:"cwd"`
		Files        []string         `json:"files"`
		Skills       []prompt.Skill   `json:"skills"`
		Skipped      []prompt.Skipped `json:"skipped"`
		Template     string           `json:"template"`
		SystemPrompt string           `json:"systemPrompt"`
	}{resolved.cwd, []string{}, loaded.Skills, loaded.Skipped, template, text}
	for _, file := range loaded.Files {
		response.Files = append(response.Files, file.Path)
	}
	writeJSON(w, http.StatusOK, response)
	return nil
}

func checkScript(runtime events.RuntimeName, script string) error {
	switch {
	case runtime.String() == "scripted" && script == "":
		return errors.New("the scripted runtime needs --script")
	case runtime.String() != "scripted" && script != "":
		return fmt.Errorf("--script is only for the scripted runtime, not %s", runtime)
	case script != "":
		return scripted.Check(script)
	}
	return nil
}

func (a *api) listSessions(w http.ResponseWriter, r *http.Request, _ caller) error {
	var spawnedBy *events.SessionID
	if raw := r.URL.Query().Get("spawnedBy"); raw != "" {
		id, err := events.ParseSessionID(raw)
		if err != nil {
			return badRequest(err)
		}
		spawnedBy = &id
	}
	filter := list_sessions.Unarchived
	switch r.URL.Query().Get("archived") {
	case "":
	case "only":
		filter = list_sessions.OnlyArchived
	case "all":
		filter = list_sessions.All
	default:
		return badRequest(errors.New(`archived must be "only" or "all"`))
	}
	query := list_sessions.Query{Filter: filter, SpawnedBy: spawnedBy}
	switch r.URL.Query().Get("children") {
	case "":
	case "true":
		query.Children = true
	default:
		return badRequest(errors.New(`children must be "true"`))
	}
	if raw := r.URL.Query().Get("cwd"); raw != "" {
		dir, err := events.ParseDir(raw)
		if err != nil {
			return badRequest(err)
		}
		query.Cwd = &dir
	}
	sessions, err := list_sessions.List(r.Context(), a.store, query)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, sessions)
	return nil
}

func (a *api) showSession(w http.ResponseWriter, r *http.Request, _ caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	session, err := show_session.Show(r.Context(), a.store, id)
	if err != nil {
		return err
	}
	// Clients, maybe on another machine, shorten the session's paths with it.
	writeJSON(w, http.StatusOK, struct {
		show_session.Session
		Home string `json:"home"`
	}{session, a.cfg.Home})
	return nil
}

func (a *api) sendMessage(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	var body struct {
		Text   string `json:"text"`
		Images []struct {
			Number int    `json:"number"`
			Data   []byte `json:"data"`
		} `json:"images"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		if errors.As(err, new(*http.MaxBytesError)) {
			return badRequest(fmt.Errorf("the message is over %d bytes; its images may be at most %d bytes (5 MB) in all", maxBody, send_message.MaxMessageImageBytes))
		}
		return badRequest(err)
	}
	var uploads []send_message.Upload
	for _, image := range body.Images {
		uploads = append(uploads, send_message.Upload{Number: image.Number, Data: image.Data})
	}
	messageID, err := events.NewMessageID(a.cfg.NewID())
	if err != nil {
		return err
	}
	command, err := send_message.Parse(id, messageID.String(), body.Text, uploads)
	if err != nil {
		return badRequest(err)
	}
	if schedule := r.Header.Get("Hark-Schedule"); schedule != "" {
		if command, err = command.FromSchedule(schedule); err != nil {
			return badRequest(err)
		}
	}
	if err := a.manager.SendFrom(c.window, id, messageID, func() error {
		return send_message.Handle(r.Context(), a.store, c.actor, c.client, command)
	}); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]string{"messageId": messageID.String()})
	return nil
}

func (a *api) nextImage(w http.ResponseWriter, r *http.Request, _ caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	next, err := send_message.NextImage(r.Context(), a.store, id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]int{"nextImage": next})
	return nil
}

func (a *api) showImage(w http.ResponseWriter, r *http.Request, _ caller) error {
	id, err := events.ParseImageID(r.PathValue("id"))
	if err != nil {
		return badRequest(err)
	}
	image, err := a.store.Image(r.Context(), id.String())
	if errors.Is(err, core.ErrImageNotFound) {
		return httpError{http.StatusNotFound, fmt.Errorf("image %s does not exist", id)}
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", image.MediaType)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.WriteHeader(http.StatusOK)
	w.Write(image.Data)
	return nil
}

func (a *api) appendClientEvent(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	var body struct {
		Type    string         `json:"type"`
		Payload jsontext.Value `json:"payload"`
		Window  *string        `json:"window"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	command, err := append_client_event.Parse(id, body.Type, body.Payload)
	if err != nil {
		return badRequest(err)
	}
	if body.Window != nil {
		window, err := core.ParseWindowID(*body.Window)
		if err != nil {
			return badRequest(err)
		}
		if err := append_client_event.Deliver(r.Context(), a.store, a.windows, window, c.actor, c.client, command); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]bool{"delivered": true})
		return nil
	}
	position, err := append_client_event.Handle(r.Context(), a.store, c.actor, c.client, command)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, struct {
		Position int64 `json:"position"`
	}{position})
	return nil
}

func (a *api) readMessages(w http.ResponseWriter, r *http.Request, _ caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("last") == "1" {
		last, err := read_messages.Last(r.Context(), a.store, id)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, last)
		return nil
	}
	messages, err := read_messages.Read(r.Context(), a.store, id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, messages)
	return nil
}

func (a *api) killSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	killed, err := kill_session.Handle(r.Context(), a.store, c.actor, c.client, kill_session.Parse(id))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID events.SessionID   `json:"sessionId"`
		Status    string             `json:"status"`
		Killed    []events.SessionID `json:"killed"`
	}{id, "killed", killed})
	return nil
}

func (a *api) archiveSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	archived, err := archive_session.Handle(r.Context(), a.store, c.actor, c.client, archive_session.Parse(id))
	if err != nil {
		return err
	}
	session, err := show_session.Show(r.Context(), a.store, id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID events.SessionID   `json:"sessionId"`
		Status    sessions.Status    `json:"status"`
		Archived  []events.SessionID `json:"archived"`
	}{id, session.Status, archived})
	return nil
}

func (a *api) unarchiveSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	if err := unarchive_session.Handle(r.Context(), a.store, c.actor, c.client, unarchive_session.Parse(id)); err != nil {
		return err
	}
	session, err := show_session.Show(r.Context(), a.store, id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID events.SessionID `json:"sessionId"`
		Status    sessions.Status  `json:"status"`
	}{id, session.Status})
	return nil
}

// Compacting only records the request here; the process manager reacts to it.
func (a *api) compactSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	position, err := request_compaction.Handle(r.Context(), a.store, c.actor, c.client, request_compaction.Parse(id, a.manager.CanCompact))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID events.SessionID `json:"sessionId"`
		Position  int64            `json:"position"`
	}{id, position})
	return nil
}

func (a *api) sessionHistory(w http.ResponseWriter, r *http.Request, _ caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	query := r.URL.Query()
	transcript, err := loop.ReadTranscript(r.Context(), a.store, id, loop.TranscriptOptions{All: query.Get("all") == "1", Fit: query.Get("fit") == "1"})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, transcript)
	return nil
}

func (a *api) replaceContext(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	body := struct {
		UpTo             int64                   `json:"upTo"`
		Text             string                  `json:"text"`
		RuntimeSessionID string                  `json:"runtimeSessionId"`
		Usage            events.ReplacementUsage `json:"usage"`
		CostUSD          events.ReplacementCost  `json:"costUsd"`
	}{Usage: events.UnknownReplacementUsage(), CostUSD: events.UnknownReplacementCost()}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		if errors.As(err, new(*http.MaxBytesError)) {
			return badRequest(replace_context.ErrTooLong{Size: fmt.Sprintf("the request is over %d bytes", maxBody)})
		}
		return badRequest(err)
	}
	command, err := replace_context.Parse(id, body.UpTo, body.Text, body.RuntimeSessionID, body.Usage, body.CostUSD)
	if err != nil {
		return badRequest(err)
	}
	position, err := replace_context.Handle(r.Context(), a.store, c.actor, c.client, command)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID events.SessionID `json:"sessionId"`
		Position  int64            `json:"position"`
	}{id, position})
	return nil
}

func (a *api) requestRun(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	var body struct {
		After        string   `json:"after"`
		HoldNextTurn bool     `json:"holdNextTurn"`
		Command      []string `json:"command"`
		Cwd          string   `json:"cwd"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	cwd, err := events.ParseDir(cmp.Or(body.Cwd, a.cfg.Home))
	if err == nil {
		err = checkCwd(cwd)
	}
	if err != nil {
		return badRequest(err)
	}
	runID, err := events.NewRunID(a.cfg.NewID())
	if err != nil {
		return err
	}
	command, err := request_run.Parse(id, runID, body.After, body.HoldNextTurn, body.Command, cwd, c.spawner)
	if err != nil {
		return badRequest(err)
	}
	position, err := request_run.Handle(r.Context(), a.store, c.actor, c.client, command)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, struct {
		SessionID events.SessionID `json:"sessionId"`
		RunID     events.RunID     `json:"runId"`
		Position  int64            `json:"position"`
	}{id, runID, position})
	return nil
}

func (a *api) titleSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	var body struct {
		Title string `json:"title"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	command, err := title_session.Parse(id, body.Title)
	if err != nil {
		return badRequest(err)
	}
	if err := title_session.Handle(r.Context(), a.store, c.actor, c.client, command); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID events.SessionID    `json:"sessionId"`
		Title     events.SessionTitle `json:"title"`
	}{id, command.Title()})
	return nil
}

// Interrupting records nothing itself: the turn's end carries who interrupted it.
func (a *api) interruptSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	if err := sessions.MustExist(r.Context(), a.store, id); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID   events.SessionID `json:"sessionId"`
		Interrupted bool             `json:"interrupted"`
	}{id, a.manager.Interrupt(id, c.actor, c.client)})
	return nil
}

func (a *api) subscribeSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	var body struct {
		Events []string `json:"events"`
	}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest(err)
	}
	command, err := subscribe_session.Parse(id, c.spawner, body.Events)
	if err != nil {
		return badRequest(err)
	}
	subscribed, err := subscribe_session.Handle(r.Context(), a.store, c.actor, c.client, command)
	if err != nil {
		return err
	}
	subscriber, _ := c.spawner.Session()
	writeJSON(w, http.StatusOK, events.Subscribed{SessionID: id, Subscriber: subscriber, Events: subscribed})
	return nil
}

func (a *api) unsubscribeSession(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	command, err := unsubscribe_session.Parse(id, c.spawner)
	if err != nil {
		return badRequest(err)
	}
	unsubscribed, err := unsubscribe_session.Handle(r.Context(), a.store, c.actor, c.client, command)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		SessionID    events.SessionID `json:"sessionId"`
		Unsubscribed bool             `json:"unsubscribed"`
	}{id, unsubscribed})
	return nil
}

func (a *api) runtimeNames() string {
	var names []string
	for name := range maps.Keys(a.runtimes) {
		names = append(names, name.String())
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
