package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

type MCPConnectionConfig struct {
	Transport   string   `json:"transport"`
	Command     string   `json:"command,omitempty"`
	Args        []string `json:"args,omitempty"`
	CWD         string   `json:"cwd,omitempty"` // empty means the actual execution directory
	URL         string   `json:"url,omitempty"`
	Auth        string   `json:"auth"` // none, manual, oauth
	ClientID    string   `json:"clientId,omitempty"`
	RedirectURI string   `json:"redirectUri,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
}

type MCPCatalog struct {
	Tools     []*mcp.Tool `json:"tools"`
	Resources bool        `json:"resources"`
	Revision  string      `json:"revision"`
}

type MCPConnection struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Revision      string              `json:"revision"`
	Config        MCPConnectionConfig `json:"config"`
	CredentialID  string              `json:"credentialId,omitempty"`
	Catalog       *MCPCatalog         `json:"catalog,omitempty"`
	LastTestAt    string              `json:"lastTestAt,omitempty"`
	LastTestError string              `json:"lastTestError,omitempty"`
}

// Only reference protected credentials, never copy tokens into run snapshots.
type MCPConnectionSnapshot struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Revision     string              `json:"revision"`
	Config       MCPConnectionConfig `json:"config"`
	CredentialID string              `json:"credentialId,omitempty"`
	Selection    MCPSelection        `json:"selection"`
	Catalog      *MCPCatalog         `json:"catalog,omitempty"`
}

type mcpCredential struct {
	Environment  map[string]string `json:"environment,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Bearer       string            `json:"bearer,omitempty"`
	ClientSecret string            `json:"clientSecret,omitempty"`
	Token        *oauth2.Token     `json:"token,omitempty"`
	OAuthConfig  *oauth2.Config    `json:"oauthConfig,omitempty"`
	Resource     string            `json:"resource,omitempty"`
}

var connectionIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func validLibraryConnectionID(id string) bool { return connectionIDPattern.MatchString(id) }

func snapshotMCPConnection(c MCPConnection, selection MCPSelection) MCPConnectionSnapshot {
	data, _ := json.Marshal(c)
	var clone MCPConnection
	_ = json.Unmarshal(data, &clone)
	return MCPConnectionSnapshot{ID: clone.ID, Name: clone.Name, Revision: clone.Revision, Config: clone.Config, CredentialID: clone.CredentialID, Selection: selection, Catalog: clone.Catalog}
}

func safeMCPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, errors.New("Use an HTTP(S) endpoint without credentials, query or fragment; put credentials in secret headers.")
	}
	return u, nil
}

func validateMCPConfig(c MCPConnectionConfig) error {
	if c.Auth != "none" && c.Auth != "manual" && c.Auth != "oauth" {
		return errors.New("Select none, manual or oauth authentication.")
	}
	if len(c.Args) > 128 || len(c.Scopes) > 64 || len(c.ClientID) > 2048 {
		return errors.New("MCP configuration exceeds limits.")
	}
	for _, arg := range c.Args {
		if len(arg) > 8192 || strings.ContainsRune(arg, 0) {
			return errors.New("Invalid command argument.")
		}
	}
	if c.CWD != "" {
		if !filepath.IsAbs(c.CWD) {
			return errors.New("MCP directory must be absolute or empty for the execution directory.")
		}
		if info, err := os.Stat(c.CWD); err != nil || !info.IsDir() {
			return errors.New("MCP directory is unavailable on the engine computer.")
		}
	}
	switch c.Transport {
	case "stdio":
		if c.Command == "" || len(c.Command) > 4096 || strings.ContainsRune(c.Command, 0) || c.Auth == "oauth" {
			return errors.New("Stdio requires an executable and does not use HTTP OAuth.")
		}
	case "http":
		if _, err := safeMCPURL(c.URL); err != nil {
			return err
		}
		if c.Auth == "oauth" {
			u, err := safeMCPURL(c.RedirectURI)
			if err != nil || (u.Scheme != "https" && !loopbackHost(u.Host)) || !strings.HasSuffix(u.Path, "/api/library/mcp/oauth/callback") {
				return errors.New("OAuth redirect must reach this engine's /api/library/mcp/oauth/callback via HTTPS (HTTP only on loopback) and be accepted by the provider.")
			}
		}
	default:
		return errors.New("Select stdio or Streamable HTTP.")
	}
	return nil
}

func (a *app) readMCPCredential(id string) (mcpCredential, error) {
	var result mcpCredential
	if id == "" {
		return result, nil
	}
	a.mu.Lock()
	blob, exists := a.state.MCPCredentials[id]
	if a.store != nil {
		err := a.store.readSnapshot(context.Background(), func(tx *sql.Tx) error {
			return decodeSQLiteRecord(context.Background(), tx, "mcp_credentials", id, 16<<20, &blob)
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			a.mu.Unlock()
			return result, err
		}
		exists = err == nil
	}
	a.mu.Unlock()
	if !exists {
		return result, errors.New("MCP credentials were disconnected or removed; authenticate again.")
	}
	data, err := unprotectMCPCredential(blob, mcpCredentialStorage{Directory: a.dir, Existing: true})
	if err != nil {
		return result, err
	}
	if json.Unmarshal(data, &result) != nil {
		return result, errors.New("Invalid decrypted MCP credential format.")
	}
	return result, nil
}

type mcpCredentialStorage struct {
	Directory string
	Existing  bool
}

func (a *app) protectCredential(c mcpCredential) ([]byte, error) {
	storage := mcpCredentialStorage{Directory: a.dir}
	a.mu.Lock()
	storage.Existing = len(a.state.MCPCredentials) > 0
	var err error
	if a.store != nil {
		err = a.store.readers.QueryRowContext(context.Background(), existingProtectedCredentialsSQL).Scan(&storage.Existing)
	}
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return protectCredential(c, storage)
}

func protectCredential(c mcpCredential, storage ...mcpCredentialStorage) ([]byte, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return protectMCPCredential(data, storage...)
}

func publicMCPConnection(c MCPConnection) map[string]any {
	return map[string]any{"id": c.ID, "name": c.Name, "revision": c.Revision, "config": c.Config, "credentialsConfigured": c.CredentialID != "", "catalog": c.Catalog, "lastTestAt": c.LastTestAt, "lastTestError": c.LastTestError}
}

type mcpConnectionSave struct {
	Name          string              `json:"name"`
	Revision      string              `json:"revision"`
	Config        MCPConnectionConfig `json:"config"`
	Secrets       *mcpCredential      `json:"secrets"`
	RemoveSecrets bool                `json:"removeSecrets"`
}

func (a *app) saveMCPConnection(w http.ResponseWriter, r *http.Request) {
	var body mcpConnectionSave
	if !decode(w, r, &body) {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	c, err := a.saveMCPConnectionConfig(r.Context(), r.PathValue("connectionID"), body, nil)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	// Only Library saves start a server. Agent registration is configuration-only.
	if a.canDiscoverOnSave(c) {
		updated, err := a.refreshMCPCatalog(r.Context(), c)
		if err != nil {
			// The configuration already committed. Don't encourage a duplicate POST.
			result := publicMCPConnection(c)
			result["discoveryWarning"] = "Connection saved, but discovery results could not be saved. Refresh Library and retry Test connection."
			respond(w, 200, result)
			return
		}
		c = updated
	}
	respond(w, 200, publicMCPConnection(c))
}

func (a *app) canDiscoverOnSave(c MCPConnection) bool {
	if c.Config.Transport == "stdio" && c.Config.CWD == "" {
		return false
	}
	if c.Config.Auth == "oauth" {
		// A configured client secret alone is not an authorized connection.
		credential, err := a.readMCPCredential(c.CredentialID)
		return err != nil || credential.Token != nil && credential.OAuthConfig != nil
	}
	return c.Config.Auth == "none" || c.CredentialID != ""
}

// canSaveLocked, when supplied by a turn, rechecks its ownership under a.mu
// immediately before the library write.
func (a *app) saveMCPConnectionConfig(ctx context.Context, id string, body mcpConnectionSave, canSaveLocked func() bool) (MCPConnection, error) {
	if _, ok := cleanLabel(body.Name, 100); !ok {
		return MCPConnection{}, controlError(400, "Enter a connection name.")
	}
	if err := validateMCPConfig(body.Config); err != nil {
		return MCPConnection{}, controlError(400, err.Error())
	}
	// Tokens and discovered endpoints can only be produced by OAuth, not injected through CRUD.
	if body.Secrets != nil {
		if body.Config.Transport == "http" && body.Config.Auth == "none" && (len(body.Secrets.Headers) > 0 || body.Secrets.Bearer != "" || body.Secrets.ClientSecret != "") {
			return MCPConnection{}, controlError(400, "Select manual or OAuth authentication before setting HTTP secrets.")
		}
		if body.Secrets.Token != nil || body.Secrets.OAuthConfig != nil || body.Secrets.Resource != "" {
			return MCPConnection{}, controlError(400, "OAuth tokens cannot be supplied through connection editing.")
		}
		if len(body.Secrets.Environment) > 100 || len(body.Secrets.Headers) > 50 {
			return MCPConnection{}, controlError(400, "Too many environment variables or headers.")
		}
		for key, value := range body.Secrets.Environment {
			if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
				return MCPConnection{}, controlError(400, "Invalid environment variable.")
			}
		}
		for key, value := range body.Secrets.Headers {
			if !regexp.MustCompile(`^[A-Za-z0-9-]+$`).MatchString(key) || strings.ContainsAny(value, "\r\n\x00") || slices.Contains([]string{"host", "content-length", "connection", "cookie", "mcp-session-id", "mcp-protocol-version"}, strings.ToLower(key)) {
				return MCPConnection{}, controlError(400, "Invalid or reserved secret header.")
			}
		}
	}
	a.libraryMu.Lock()
	defer a.libraryMu.Unlock()
	a.mu.Lock()
	old, exists, readErr := a.mcpConnectionLocked(ctx, id)
	connectionCount := len(a.state.MCPConnections)
	recovering := len(a.state.LibraryDeletions) > 0
	a.mu.Unlock()
	if readErr != nil {
		return MCPConnection{}, readErr
	}
	if recovering {
		return MCPConnection{}, controlError(409, "A library deletion needs recovery before editing connections.")
	}
	if !exists && connectionCount >= 64 {
		return MCPConnection{}, controlError(409, "Library supports at most 64 MCP connections.")
	}
	if id != "" && (!exists || old.Revision != body.Revision) {
		return MCPConnection{}, controlError(409, "Connection changed. Reload before saving.")
	}
	c := MCPConnection{ID: old.ID, Name: strings.TrimSpace(body.Name), Config: body.Config, CredentialID: old.CredentialID}
	if !exists {
		c.ID = newID()
	}
	if body.RemoveSecrets || exists && (old.Config.URL != c.Config.URL || old.Config.Auth != c.Config.Auth || old.Config.ClientID != c.Config.ClientID || old.Config.RedirectURI != c.Config.RedirectURI) {
		c.CredentialID = ""
	}
	var blob []byte
	var err error
	if body.Secrets != nil {
		blob, err = a.protectCredential(*body.Secrets)
		if err != nil {
			return MCPConnection{}, controlError(500, err.Error())
		}
		c.CredentialID = newID()
	}
	// A rename or unchanged save can retain the last good catalog if offline.
	if exists && old.CredentialID == c.CredentialID && permissionHash(old.Config) == permissionHash(c.Config) {
		c.Catalog, c.LastTestAt, c.LastTestError = old.Catalog, old.LastTestAt, old.LastTestError
	}
	c.Revision = newID()
	a.mu.Lock()
	defer a.mu.Unlock()
	if canSaveLocked != nil && (ctx.Err() != nil || !canSaveLocked()) {
		return MCPConnection{}, errors.New("Tool turn is no longer active.")
	}
	if a.store != nil {
		err = a.sqlSaveMCPConnectionLocked(ctx, c, old, exists, blob)
	} else {
		err = a.commitLocked(func(d *diskState) {
			if d.MCPConnections == nil {
				d.MCPConnections = map[string]MCPConnection{}
			}
			if d.MCPCredentials == nil {
				d.MCPCredentials = map[string][]byte{}
			}
			d.MCPConnections[c.ID] = c
			if blob != nil {
				d.MCPCredentials[c.CredentialID] = blob
			}
			pruneMCPCredentials(d)
		})
	}
	if err != nil {
		return MCPConnection{}, err
	}
	return c, nil
}

func (a *app) testMCPConnection(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	a.mu.Lock()
	c, exists, readErr := a.mcpConnectionLocked(r.Context(), r.PathValue("connectionID"))
	a.mu.Unlock()
	if readErr != nil {
		sqlHTTPError(w, readErr)
		return
	}
	if !exists {
		fail(w, 404, "Connection not found.")
		return
	}
	// Testing never infers an execution directory from the selected client project.
	if c.Config.Transport == "stdio" && c.Config.CWD == "" {
		fail(w, 400, "Set a fixed directory to test this local server; turns otherwise use their execution directory.")
		return
	}
	c, err := a.refreshMCPCatalog(r.Context(), c)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	respond(w, 200, publicMCPConnection(c))
}

// Probe without holding Library or credential locks. A failed probe is a saved
// diagnostic; only a failure to commit the result is returned to the caller.
func (a *app) refreshMCPCatalog(parent context.Context, c MCPConnection) (MCPConnection, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	live, err := a.connectMCP(ctx, snapshotMCPConnection(c, MCPSelection{ConnectionID: c.ID}), c.Config.CWD, nil)
	var catalog *MCPCatalog
	if err == nil {
		catalog, err = discoverMCPCatalog(ctx, live.session)
		if err == nil && live.catalogChanged.Load() {
			err = errors.New("MCP catalog changed during discovery.")
		}
		err = errors.Join(err, live.close())
	}
	message := ""
	if err != nil {
		message = "Connection test failed. Check the executable, endpoint and authentication on the engine computer."
		catalog = nil
	}
	a.libraryMu.Lock()
	defer a.libraryMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	apply := func(current MCPConnection) error {
		if current.Revision != c.Revision || current.CredentialID != c.CredentialID {
			return controlError(409, "Connection changed during the test. Reload.")
		}
		current.LastTestAt, current.LastTestError = now(), message
		if catalog != nil {
			current.Catalog = catalog
		}
		c = current
		return nil
	}
	if a.store != nil {
		persistErr := a.writeSQLLocked(parent, func(st *sqliteSessionTx) error {
			var current MCPConnection
			if err := decodeSQLiteRecord(st.ctx, st.tx, "mcp_connections", c.ID, 8<<20, &current); err != nil {
				return err
			}
			if err := apply(current); err != nil {
				return err
			}
			return st.putRoot("mcp_connections", c.ID, c)
		})
		return c, persistErr
	}
	if err := apply(a.state.MCPConnections[c.ID]); err != nil {
		return c, err
	}
	return c, a.commitLocked(func(d *diskState) { d.MCPConnections[c.ID] = c })
}
