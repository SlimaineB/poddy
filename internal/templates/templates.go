package templates

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/template"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"poddy/internal/links"
	"sigs.k8s.io/yaml"
)

const (
	WorkspacePath         = "/home/dev"
	DefaultWorkspaceUser  = "dev"
	DefaultWorkspaceUID   = int64(1000)
	DefaultWorkspaceGID   = int64(1000)
	DefaultWorkspaceFSGID = int64(1000)
	SSHCommand            = "/usr/local/bin/poddy-ssh-start"
)

var (
	parameterName       = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	envName             = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	workspacePathFormat = regexp.MustCompile(`^/(?:[A-Za-z0-9._@+-]+)(?:/[A-Za-z0-9._@+-]+)*$`)
	workspaceUserFormat = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

type ParameterOption struct {
	Name        string `json:"name,omitempty" yaml:"name,omitempty"`
	Label       string `json:"label,omitempty" yaml:"label,omitempty"`
	Value       string `json:"value" yaml:"value"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

type Parameter struct {
	Name        string            `json:"name" yaml:"name"`
	DisplayName string            `json:"displayName,omitempty" yaml:"displayName,omitempty"`
	Description string            `json:"description" yaml:"description"`
	Type        string            `json:"type" yaml:"type"`
	Default     string            `json:"default" yaml:"default"`
	Required    bool              `json:"required" yaml:"required"`
	Options     []ParameterOption `json:"options,omitempty" yaml:"options,omitempty"`
}

type ExternalAuth struct {
	ID       string   `json:"id" yaml:"id"`
	Optional bool     `json:"optional,omitempty" yaml:"optional,omitempty"`
	Env      []string `json:"env,omitempty" yaml:"env,omitempty"`
}

type Template struct {
	Name               string            `json:"name" yaml:"name"`
	DisplayName        string            `json:"displayName" yaml:"displayName"`
	Description        string            `json:"description" yaml:"description"`
	Image              string            `json:"image" yaml:"image"`
	Version            string            `json:"version" yaml:"version"`
	WorkspacePath      string            `json:"workspacePath,omitempty" yaml:"workspacePath,omitempty"`
	HomePath           string            `json:"homePath,omitempty" yaml:"homePath,omitempty"`
	WorkspaceUser      string            `json:"workspaceUser,omitempty" yaml:"workspaceUser,omitempty"`
	WorkspaceUID       *int64            `json:"workspaceUID,omitempty" yaml:"workspaceUID,omitempty"`
	WorkspaceGID       *int64            `json:"workspaceGID,omitempty" yaml:"workspaceGID,omitempty"`
	FSGroup            *int64            `json:"fsGroup,omitempty" yaml:"fsGroup,omitempty"`
	SupplementalGroups []int64           `json:"supplementalGroups,omitempty" yaml:"supplementalGroups,omitempty"`
	Labels             map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	AllowedSecrets     []string          `json:"allowedSecrets,omitempty" yaml:"allowedSecrets,omitempty"`
	AllowPrivileged    bool              `json:"allowPrivileged,omitempty" yaml:"allowPrivileged,omitempty"`
	Parameters         []Parameter       `json:"parameters" yaml:"parameters"`
	Links              []links.Link      `json:"links,omitempty" yaml:"links,omitempty"`
	ExternalAuth       []ExternalAuth    `json:"externalAuth,omitempty" yaml:"externalAuth,omitempty"`
	Pod                string            `json:"-" yaml:"-"`
}

type Info struct {
	Name               string            `json:"name"`
	DisplayName        string            `json:"displayName"`
	Description        string            `json:"description"`
	Image              string            `json:"image"`
	Version            string            `json:"version"`
	Parameters         []Parameter       `json:"parameters"`
	Links              []links.Link      `json:"links,omitempty"`
	ExternalAuth       []ExternalAuth    `json:"externalAuth,omitempty"`
	WorkspacePath      string            `json:"workspacePath,omitempty"`
	HomePath           string            `json:"homePath,omitempty"`
	WorkspaceUser      string            `json:"workspaceUser,omitempty"`
	WorkspaceUID       *int64            `json:"workspaceUID,omitempty"`
	WorkspaceGID       *int64            `json:"workspaceGID,omitempty"`
	FSGroup            *int64            `json:"fsGroup,omitempty"`
	SupplementalGroups []int64           `json:"supplementalGroups,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
	AllowedSecrets     []string          `json:"allowedSecrets,omitempty"`
}

type Catalog struct {
	mu               sync.RWMutex
	templates        map[string]*Template
	versions         map[string]map[string]*Template
	active           map[string]string
	dir              string
	imageRegistry    string
	imageRegistryMap map[string]string
	onReload         func()
}

// Source is a template loaded from an external store, such as a Kubernetes
// ConfigMap. Name is used when template.yaml does not set a name.
type Source struct {
	Name     string
	Version  string
	Template []byte
	Pod      []byte
	// Active marks the version served for new workspaces. When a template has
	// a single version, Active may be false and that version is used.
	Active bool
}

type Data struct {
	Name               string
	Namespace          string
	PodName            string
	PVCName            string
	Image              string
	Owner              string
	Username           string
	Email              string
	Region             string
	Labels             map[string]string
	Parameters         map[string]string
	Storage            string
	AuthorizedKeys     string
	SSHCommand         string
	WorkspacePath      string
	HomePath           string
	WorkspaceUser      string
	WorkspaceUID       int64
	WorkspaceGID       int64
	FSGroup            int64
	SupplementalGroups []int64
	WorkspaceGroups    string
	AllowedSecrets     []string
	AllowPrivileged    bool
}

func (d Data) Param(name string) string {
	return d.Parameters[name]
}

func quoteValue(value any) string {
	return strconv.Quote(fmt.Sprint(value))
}

func Load(dir string) (*Catalog, error) {
	return loadSources(dir, nil)
}

// LoadSources builds a catalog from externally pushed sources. It is used by
// the Kubernetes ConfigMap watcher. The catalog is empty when no sources are
// provided; the portal starts without templates and picks them up when they
// are installed.
func LoadSources(sources []Source) (*Catalog, error) {
	return loadSources("", sources)
}

func loadSources(dir string, sources []Source) (*Catalog, error) {
	c := &Catalog{
		templates: map[string]*Template{},
		versions:  map[string]map[string]*Template{},
		active:    map[string]string{},
		dir:       dir,
	}
	if dir != "" {
		if err := c.loadFS(os.DirFS(dir), "."); err != nil {
			return nil, err
		}
	}

	groups := map[string][]Source{}
	order := make([]string, 0, len(sources))
	for _, source := range sources {
		if _, ok := groups[source.Name]; !ok {
			order = append(order, source.Name)
		}
		groups[source.Name] = append(groups[source.Name], source)
	}
	for _, name := range order {
		group := groups[name]
		active := -1
		for i, source := range group {
			if !source.Active {
				continue
			}
			if active != -1 {
				return nil, fmt.Errorf("template %q has multiple active versions", name)
			}
			active = i
		}
		if active == -1 {
			if len(group) != 1 {
				return nil, fmt.Errorf("template %q has %d versions but none is active", name, len(group))
			}
			active = 0
		}
		for i, source := range group {
			tmpl, err := c.parseTemplate(name, source.Template, source.Pod, source.Version)
			if err != nil {
				return nil, err
			}
			c.storeTemplate(tmpl, i == active)
		}
	}
	return c, nil
}

func (c *Catalog) loadFS(fsys fs.FS, root string) error {
	entries, err := fs.ReadDir(fsys, root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			if err := c.loadTemplate(fsys, name, path.Join(root, name)); err != nil {
				return err
			}
			continue
		}
		if !strings.HasSuffix(name, ".template.yaml") {
			continue
		}
		templateName := strings.TrimSuffix(name, ".template.yaml")
		if templateName == "" {
			continue
		}
		if err := c.loadFlatTemplate(fsys, root, templateName); err != nil {
			return err
		}
	}
	return nil
}

func (c *Catalog) loadTemplate(fsys fs.FS, name, dir string) error {
	data, err := fs.ReadFile(fsys, path.Join(dir, "template.yaml"))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	pod, err := fs.ReadFile(fsys, path.Join(dir, "pod.yaml"))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return c.addTemplate(name, data, pod, "")
}

func (c *Catalog) loadFlatTemplate(fsys fs.FS, root, name string) error {
	data, err := fs.ReadFile(fsys, path.Join(root, name+".template.yaml"))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	pod, err := fs.ReadFile(fsys, path.Join(root, name+".pod.yaml"))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return c.addTemplate(name, data, pod, "")
}

func (c *Catalog) addTemplate(name string, data, pod []byte, version string) error {
	t, err := c.parseTemplate(name, data, pod, version)
	if err != nil {
		return err
	}
	c.storeTemplate(t, true)
	return nil
}

func (c *Catalog) parseTemplate(name string, data, pod []byte, version string) (*Template, error) {
	var t Template
	if err := yaml.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if t.Name == "" {
		t.Name = name
	}
	if t.Name != name {
		return nil, fmt.Errorf("%s: template name %q does not match key", name, t.Name)
	}
	t.Pod = string(pod)
	if version != "" {
		t.Version = version
	}
	if t.DisplayName == "" {
		t.DisplayName = t.Name
	}
	t.Links = links.Normalize(t.Links)
	t.normalizeParameters()
	if err := t.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &t, nil
}

func (c *Catalog) storeTemplate(t *Template, active bool) {
	if c.versions == nil {
		c.versions = map[string]map[string]*Template{}
	}
	if c.versions[t.Name] == nil {
		c.versions[t.Name] = map[string]*Template{}
	}
	c.versions[t.Name][t.Version] = t
	if !active {
		return
	}
	if c.templates == nil {
		c.templates = map[string]*Template{}
	}
	if c.active == nil {
		c.active = map[string]string{}
	}
	c.templates[t.Name] = t
	c.active[t.Name] = t.Version
}

// Reload replaces the catalog with a freshly loaded copy. If loading fails, the
// current catalog stays active. Templates already returned by Get remain valid.
func (c *Catalog) Reload(dir string) error {
	next, err := Load(dir)
	if err != nil {
		return err
	}
	c.swap(next)
	return nil
}

// ReloadSources replaces the catalog with the configured directory templates
// plus sources. If loading fails, the current catalog stays active.
func (c *Catalog) ReloadSources(sources []Source) error {
	c.mu.RLock()
	dir := c.dir
	c.mu.RUnlock()
	next, err := loadSources(dir, sources)
	if err != nil {
		return err
	}
	c.swap(next)
	return nil
}

func (c *Catalog) swap(next *Catalog) {
	c.mu.Lock()
	c.templates = next.templates
	c.versions = next.versions
	c.active = next.active
	c.dir = next.dir
	onReload := c.onReload
	c.mu.Unlock()
	if onReload != nil {
		onReload()
	}
}

func (c *Catalog) SetImageRegistry(registry string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.imageRegistry = strings.TrimSuffix(strings.TrimSpace(registry), "/")
}

func (c *Catalog) SetImageRegistryMap(mappings map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(mappings) == 0 {
		c.imageRegistryMap = nil
		return
	}
	c.imageRegistryMap = make(map[string]string, len(mappings))
	for key, value := range mappings {
		c.imageRegistryMap[key] = value
	}
}

// SetOnReload registers a callback invoked after the catalog is replaced.
func (c *Catalog) SetOnReload(fn func()) {
	c.mu.Lock()
	c.onReload = fn
	c.mu.Unlock()
}

// Snapshot returns a stable copy of the current templates, including pod
// templates. It is used by the optional metadata mirror.
func (c *Catalog) Snapshot() []Template {
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.templates))
	for name := range c.templates {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Template, 0, len(names))
	for _, name := range names {
		out = append(out, *c.templates[name])
	}
	return out
}

func (t *Template) normalizeParameters() {
	for i := range t.Parameters {
		parameter := &t.Parameters[i]
		parameter.Type = strings.ToLower(strings.TrimSpace(parameter.Type))
		switch parameter.Type {
		case "":
			parameter.Type = "string"
		case "bool":
			parameter.Type = "boolean"
		}
		for j := range parameter.Options {
			option := &parameter.Options[j]
			if option.Label == "" {
				option.Label = option.Name
			}
			if option.Name == "" {
				option.Name = option.Label
			}
			if option.Label == "" && option.Value != "" {
				option.Label = option.Value
			}
		}
	}
}

func (t *Template) validate() error {
	if t.Image == "" {
		return fmt.Errorf("image is required")
	}
	if strings.TrimSpace(t.Pod) == "" {
		return fmt.Errorf("pod template is empty")
	}
	if err := links.Validate(t.Links); err != nil {
		return err
	}
	if err := validateWorkspacePathTemplate(t.effectiveWorkspacePath()); err != nil {
		return err
	}
	if strings.TrimSpace(t.WorkspacePath) != "" && strings.TrimSpace(t.HomePath) != "" && strings.TrimSpace(t.WorkspacePath) != strings.TrimSpace(t.HomePath) {
		return fmt.Errorf("workspacePath and homePath must match when both are set")
	}
	if user := strings.TrimSpace(t.WorkspaceUser); user != "" {
		if user == "root" {
			return fmt.Errorf("workspaceUser must not be root")
		}
		if !workspaceUserFormat.MatchString(user) {
			return fmt.Errorf("invalid workspaceUser %q", user)
		}
	}
	for name, value := range map[string]*int64{"workspaceUID": t.WorkspaceUID, "workspaceGID": t.WorkspaceGID} {
		if value != nil && *value <= 0 {
			return fmt.Errorf("%s must be greater than zero", name)
		}
	}
	if t.FSGroup != nil && *t.FSGroup < 0 {
		return fmt.Errorf("fsGroup must not be negative")
	}
	for _, group := range t.SupplementalGroups {
		if group < 0 {
			return fmt.Errorf("supplementalGroups must not contain negative values")
		}
	}

	seenSecrets := map[string]bool{}
	for _, name := range t.AllowedSecrets {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("allowedSecrets must not contain empty names")
		}
		if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
			return fmt.Errorf("invalid allowed secret %q: %s", name, errs[0])
		}
		if seenSecrets[name] {
			return fmt.Errorf("duplicate allowed secret %q", name)
		}
		seenSecrets[name] = true
	}

	for key, value := range t.Labels {
		if strings.HasPrefix(key, "poddy.io/") || strings.HasPrefix(key, "app.kubernetes.io/") {
			return fmt.Errorf("label %q is reserved", key)
		}
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			return fmt.Errorf("invalid label %q: %s", key, errs[0])
		}
		if errs := validation.IsValidLabelValue(value); len(errs) > 0 {
			return fmt.Errorf("invalid label %q: %s", key, errs[0])
		}
	}

	seenAuth := map[string]bool{}
	for _, auth := range t.ExternalAuth {
		if auth.ID == "" {
			return fmt.Errorf("external auth id is required")
		}
		if seenAuth[auth.ID] {
			return fmt.Errorf("duplicate external auth %q", auth.ID)
		}
		seenAuth[auth.ID] = true
		for _, env := range auth.Env {
			if !envName.MatchString(env) {
				return fmt.Errorf("invalid external auth env %q", env)
			}
		}
	}

	seen := map[string]bool{}
	for _, p := range t.Parameters {
		if !parameterName.MatchString(p.Name) {
			return fmt.Errorf("invalid parameter name %q", p.Name)
		}
		if p.Name == "name" || p.Name == "template" {
			return fmt.Errorf("parameter name %q is reserved", p.Name)
		}
		if seen[p.Name] {
			return fmt.Errorf("duplicate parameter %q", p.Name)
		}
		seen[p.Name] = true
		switch p.Type {
		case "string", "number", "boolean":
		default:
			return fmt.Errorf("parameter %q has invalid type %q", p.Name, p.Type)
		}
		options := map[string]bool{}
		for _, option := range p.Options {
			if option.Label == "" {
				return fmt.Errorf("parameter %q has an option without a label", p.Name)
			}
			if options[option.Value] {
				return fmt.Errorf("parameter %q has duplicate option value %q", p.Name, option.Value)
			}
			options[option.Value] = true
		}
		if len(p.Options) > 0 {
			if !options[p.Default] {
				return fmt.Errorf("parameter %q default %q is not one of its options", p.Name, p.Default)
			}
			continue
		}
		if p.Default != "" {
			if err := validateParameterValue(p, p.Default); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateParameterValue(parameter Parameter, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if len(parameter.Options) > 0 {
		for _, option := range parameter.Options {
			if option.Value == value {
				return nil
			}
		}
		return fmt.Errorf("parameter %q must be one of its options", parameter.Name)
	}
	switch parameter.Type {
	case "number":
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return fmt.Errorf("parameter %q must be a number", parameter.Name)
		}
	case "boolean":
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Errorf("parameter %q must be true or false", parameter.Name)
		}
	}
	return nil
}

func (c *Catalog) List() []Info {
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.templates))
	for name := range c.templates {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Info, 0, len(names))
	for _, name := range names {
		t := c.templates[name]
		out = append(out, Info{
			Name:               t.Name,
			DisplayName:        t.DisplayName,
			Description:        t.Description,
			Image:              RewriteImageRegistryWithMap(t.Image, c.imageRegistry, c.imageRegistryMap),
			Version:            t.Version,
			Parameters:         t.Parameters,
			Links:              t.Links,
			ExternalAuth:       t.ExternalAuth,
			WorkspacePath:      t.WorkspacePath,
			HomePath:           t.HomePath,
			WorkspaceUser:      t.WorkspaceUser,
			WorkspaceUID:       t.WorkspaceUID,
			WorkspaceGID:       t.WorkspaceGID,
			FSGroup:            t.FSGroup,
			SupplementalGroups: t.SupplementalGroups,
			Labels:             t.Labels,
			AllowedSecrets:     t.AllowedSecrets,
		})
	}
	return out
}

func (c *Catalog) Get(name string) (*Template, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	t, ok := c.templates[name]
	if !ok {
		return nil, fmt.Errorf("unknown template %q", name)
	}
	return t, nil
}

func (t *Template) effectiveWorkspacePath() string {
	if raw := strings.TrimSpace(t.WorkspacePath); raw != "" {
		return raw
	}
	if raw := strings.TrimSpace(t.HomePath); raw != "" {
		return raw
	}
	return WorkspacePath
}

func (t *Template) ResolveWorkspacePath(params map[string]string) (string, error) {
	return t.ResolveWorkspacePathData(params, Data{})
}

// ResolveWorkspacePathData renders workspacePath with both parameters and
// identity fields such as Owner, Username, Email and Region. It lets a template
// place a workspace under a per-user home without coupling Poddy to one
// identity provider.
func (t *Template) ResolveWorkspacePathData(params map[string]string, data Data) (string, error) {
	resolved := make(map[string]string, len(t.Parameters)+len(params))
	for _, parameter := range t.Parameters {
		resolved[parameter.Name] = parameter.Default
	}
	for name, value := range params {
		resolved[name] = value
	}
	data.Parameters = resolved
	data = t.PrepareData(data)
	tmpl, err := workspacePathTemplate(t.effectiveWorkspacePath())
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("render workspacePath: %w", err)
	}
	return normalizeWorkspacePath(buf.String())
}

// PrepareData fills the generic workspace identity defaults used by templates.
func (t *Template) PrepareData(data Data) Data {
	if strings.TrimSpace(data.WorkspaceUser) == "" {
		data.WorkspaceUser = strings.TrimSpace(t.WorkspaceUser)
	}
	if strings.TrimSpace(data.WorkspaceUser) == "" {
		data.WorkspaceUser = DefaultWorkspaceUser
	}
	if data.WorkspaceUID == 0 {
		if t.WorkspaceUID != nil {
			data.WorkspaceUID = *t.WorkspaceUID
		} else {
			data.WorkspaceUID = DefaultWorkspaceUID
		}
	}
	if data.WorkspaceGID == 0 {
		if t.WorkspaceGID != nil {
			data.WorkspaceGID = *t.WorkspaceGID
		} else {
			data.WorkspaceGID = DefaultWorkspaceGID
		}
	}
	if data.FSGroup == 0 {
		if t.FSGroup != nil {
			data.FSGroup = *t.FSGroup
		} else {
			data.FSGroup = DefaultWorkspaceFSGID
		}
	}
	if data.SupplementalGroups == nil {
		data.SupplementalGroups = append([]int64(nil), t.SupplementalGroups...)
	}
	groups := make([]string, 0, len(data.SupplementalGroups))
	for _, group := range data.SupplementalGroups {
		groups = append(groups, strconv.FormatInt(group, 10))
	}
	data.WorkspaceGroups = strings.Join(groups, ",")
	if data.AllowedSecrets == nil {
		data.AllowedSecrets = t.AllowedSecrets
	}
	if data.HomePath == "" {
		data.HomePath = data.WorkspacePath
	}
	return data
}

func validateWorkspacePathTemplate(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	_, err := workspacePathTemplate(raw)
	return err
}

func workspacePathTemplate(raw string) (*template.Template, error) {
	tmpl, err := template.New("workspacePath").Option("missingkey=error").Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid workspacePath: %w", err)
	}
	return tmpl, nil
}

func normalizeWorkspacePath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("workspacePath is empty")
	}
	cleaned := path.Clean(value)
	if cleaned != value {
		return "", fmt.Errorf("workspacePath %q must be a clean absolute path", value)
	}
	if !workspacePathFormat.MatchString(cleaned) {
		return "", fmt.Errorf("workspacePath %q must be an absolute path without spaces or special components", value)
	}
	return cleaned, nil
}

func (t *Template) Resolve(input map[string]string) (map[string]string, error) {
	params := make(map[string]string, len(t.Parameters))
	for _, p := range t.Parameters {
		params[p.Name] = p.Default
	}
	for name, value := range input {
		if _, ok := params[name]; !ok {
			return nil, fmt.Errorf("unknown parameter %q", name)
		}
		params[name] = value
	}
	for _, p := range t.Parameters {
		value := strings.TrimSpace(params[p.Name])
		if p.Required && value == "" {
			return nil, fmt.Errorf("parameter %q is required", p.Name)
		}
		if err := validateParameterValue(p, value); err != nil {
			return nil, err
		}
	}
	return params, nil
}

func (t *Template) Render(data Data) (*corev1.Pod, error) {
	if data.Image == "" {
		data.Image = t.Image
	}
	data = t.PrepareData(data)
	if data.WorkspacePath == "" {
		workspacePath, err := t.ResolveWorkspacePathData(data.Parameters, data)
		if err != nil {
			return nil, err
		}
		data.WorkspacePath = workspacePath
	}
	if data.HomePath == "" {
		data.HomePath = data.WorkspacePath
	}
	if t.AllowPrivileged {
		data.AllowPrivileged = true
	}
	if data.Storage == "" {
		data.Storage = data.Parameters["storage"]
	}
	if data.SSHCommand == "" {
		data.SSHCommand = SSHCommand
	}
	funcs := template.FuncMap{"quote": quoteValue}
	tmpl, err := template.New("pod").Funcs(funcs).Parse(t.Pod)
	if err != nil {
		return nil, fmt.Errorf("parse pod template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render pod template: %w", err)
	}
	return ApplyDefaults(buf.Bytes(), data)
}
