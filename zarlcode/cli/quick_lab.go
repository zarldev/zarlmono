package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// Lab wiki data is historical, not a live inventory. Never relay raw JSON to a model.
const labCaveat = "Local wiki snapshot only; dates describe documentation/evidence, not current state. No live check was performed."

type labName struct {
	Name string `json:"name" doc:"Exact service ID, container/Compose service name, or host alias; not a path or address."`
}

type labDesignRequest struct {
	Topic string `json:"topic" enum:"platform,naming,groups" doc:"Which documented UniFi design topic to inspect."`
}

type labService struct {
	ID        string `json:"id"`
	Host      string `json:"host"`
	Project   string `json:"project"`
	Compose   string `json:"compose_service"`
	Container string `json:"container"`
}

type labHost struct {
	ID         string   `json:"id"`
	Alias      string   `json:"observed_hostname"`
	Roles      []string `json:"roles"`
	ServicesOn string   `json:"services_observed_on"`
}

type labDependency struct {
	Service    string `json:"service"`
	Requires   string `json:"requires"`
	Kind       string `json:"kind"`
	ObservedOn string `json:"observed_on"`
}

type labInventory struct {
	AssembledOn string `json:"assembled_on"`
	Policy      struct {
		ObservedOn string `json:"observed_on"`
	} `json:"service_record_policy"`
	Hosts        []labHost       `json:"hosts"`
	Services     []labService    `json:"services"`
	Dependencies []labDependency `json:"dependencies"`
}

type labGroup struct {
	ID      string `json:"id"`
	Purpose string `json:"purpose"`
}

type labNetwork struct {
	ConfirmedOn       string `json:"confirmed_on"`
	LatestObservation struct {
		ObservedOn string `json:"observed_on"`
	} `json:"latest_observation"`
	Infrastructure struct {
		Platform string `json:"platform"`
	} `json:"infrastructure"`
	Naming struct {
		Status             string     `json:"status"`
		MachineTheme       string     `json:"machine_theme"`
		ApplicationLabels  string     `json:"application_labels"`
		CameraLabels       string     `json:"camera_labels"`
		Groups             []labGroup `json:"groups"`
		GroupsImplyVLANs   bool       `json:"groups_imply_vlans_or_security_boundaries"`
		LiveChangesApplied bool       `json:"live_changes_applied"`
	} `json:"naming"`
}

type labResult struct {
	Source             string          `json:"source"`
	Freshness          string          `json:"freshness"`
	AssembledOn        string          `json:"assembled_on,omitempty"`
	ObservedOn         string          `json:"observed_on,omitempty"`
	ConfirmedOn        string          `json:"confirmed_on,omitempty"`
	Name               string          `json:"name,omitempty"`
	Host               string          `json:"host,omitempty"`
	Project            string          `json:"project,omitempty"`
	ComposeService     string          `json:"compose_service,omitempty"`
	Container          string          `json:"container,omitempty"`
	Roles              []string        `json:"roles,omitempty"`
	Services           []string        `json:"services,omitempty"`
	Dependencies       []labDependency `json:"dependencies,omitempty"`
	Platform           string          `json:"platform,omitempty"`
	DesignStatus       string          `json:"design_status,omitempty"`
	MachineTheme       string          `json:"machine_theme,omitempty"`
	ApplicationLabels  string          `json:"application_labels,omitempty"`
	CameraLabels       string          `json:"camera_labels,omitempty"`
	Groups             []labGroup      `json:"groups,omitempty"`
	GroupsImplyVLANs   bool            `json:"groups_imply_vlans_or_security_boundaries"`
	LiveChangesApplied bool            `json:"live_changes_applied"`
}

// labTools exposes only bounded, typed projections of the two local lab wiki documents.
func labTools() *tools.Registry {
	return tools.NewRegistry(
		tools.New(tools.ToolSpec{Name: "lab_service", Description: "Look up a documented service by exact ID, container or Compose name. Historical wiki only; no live checks, URLs, addresses or versions.", Parameters: tools.SchemaFor[labName]()}, func(_ context.Context, q labName) (labResult, error) {
			if !labLookupName(q.Name) {
				return labResult{}, tools.Validation("lab_service", "Invalid service name.")
			}
			i, err := readLabInventory()
			if err != nil {
				return labResult{}, err
			}
			var matches []labService
			for _, s := range i.Services {
				if strings.EqualFold(q.Name, s.ID) || strings.EqualFold(q.Name, s.Container) || strings.EqualFold(q.Name, s.Compose) {
					matches = append(matches, s)
				}
			}
			if len(matches) != 1 {
				return labResult{}, tools.Validation("lab_service", "Service not found or name ambiguous; use its host/service ID.")
			}
			s := matches[0]
			return labResult{Source: "inventory.json", Freshness: labCaveat, AssembledOn: labDate(i.AssembledOn), ObservedOn: labDate(i.Policy.ObservedOn), Name: labToken(s.ID), Host: labToken(s.Host), Project: labToken(s.Project), ComposeService: labToken(s.Compose), Container: labToken(s.Container)}, nil
		}),
		tools.New(tools.ToolSpec{Name: "lab_host", Description: "Look up a documented host by alias and list its service names. Historical wiki only; no addresses, domains or live state.", Parameters: tools.SchemaFor[labName]()}, func(_ context.Context, q labName) (labResult, error) {
			if !labLookupName(q.Name) {
				return labResult{}, tools.Validation("lab_host", "Invalid host alias.")
			}
			i, err := readLabInventory()
			if err != nil {
				return labResult{}, err
			}
			for _, h := range i.Hosts {
				if !strings.EqualFold(q.Name, h.ID) && !strings.EqualFold(q.Name, h.Alias) {
					continue
				}
				r := labResult{Source: "inventory.json", Freshness: labCaveat, AssembledOn: labDate(i.AssembledOn), ObservedOn: labDate(h.ServicesOn), Name: labToken(h.ID)}
				for _, role := range h.Roles {
					if v := labToken(role); v != "" {
						r.Roles = append(r.Roles, v)
					}
				}
				for _, s := range i.Services {
					if s.Host == h.ID {
						if v := labToken(s.ID); v != "" {
							r.Services = append(r.Services, v)
						}
					}
				}
				return r, nil
			}
			return labResult{}, tools.Validation("lab_host", "Host alias not found.")
		}),
		tools.New(tools.ToolSpec{Name: "lab_dependencies", Description: "Look up documented operational dependencies for one exact service ID or container name. Does not infer live Compose state.", Parameters: tools.SchemaFor[labName]()}, func(_ context.Context, q labName) (labResult, error) {
			if !labLookupName(q.Name) {
				return labResult{}, tools.Validation("lab_dependencies", "Invalid service name.")
			}
			i, err := readLabInventory()
			if err != nil {
				return labResult{}, err
			}
			var matches []labService
			for _, s := range i.Services {
				if strings.EqualFold(q.Name, s.ID) || strings.EqualFold(q.Name, s.Container) {
					matches = append(matches, s)
				}
			}
			if len(matches) != 1 {
				return labResult{}, tools.Validation("lab_dependencies", "Service not found or name ambiguous; use its host/service ID.")
			}
			r := labResult{Source: "inventory.json", Freshness: labCaveat, AssembledOn: labDate(i.AssembledOn), Name: labToken(matches[0].ID), Dependencies: []labDependency{}}
			for _, d := range i.Dependencies {
				if d.Service != matches[0].ID {
					continue
				}
				r.Dependencies = append(r.Dependencies, labDependency{Service: labToken(d.Service), Requires: labToken(d.Requires), Kind: labToken(d.Kind), ObservedOn: labDate(d.ObservedOn)})
			}
			return r, nil
		}),
		tools.New(tools.ToolSpec{Name: "lab_network_design", Description: "Read one documented UniFi platform, naming or group design topic. Not a deployment or controller inspection.", Parameters: tools.SchemaFor[labDesignRequest]()}, func(_ context.Context, q labDesignRequest) (labResult, error) {
			if q.Topic != "platform" && q.Topic != "naming" && q.Topic != "groups" {
				return labResult{}, tools.Validation("lab_network_design", "Unsupported design topic.")
			}
			n, err := readLabNetwork()
			if err != nil {
				return labResult{}, err
			}
			r := labResult{Source: "network.json", Freshness: labCaveat, ConfirmedOn: labDate(n.ConfirmedOn), ObservedOn: labDate(n.LatestObservation.ObservedOn), DesignStatus: labToken(n.Naming.Status), LiveChangesApplied: n.Naming.LiveChangesApplied}
			switch q.Topic {
			case "platform":
				if n.Infrastructure.Platform == "UniFi" {
					r.Platform = "UniFi"
				}
			case "naming":
				r.MachineTheme = labText(n.Naming.MachineTheme)
				r.ApplicationLabels = labText(n.Naming.ApplicationLabels)
				r.CameraLabels = labText(n.Naming.CameraLabels)
			case "groups":
				r.GroupsImplyVLANs = n.Naming.GroupsImplyVLANs
				for _, g := range n.Naming.Groups {
					if id := labToken(g.ID); id != "" {
						r.Groups = append(r.Groups, labGroup{ID: id, Purpose: labText(g.Purpose)})
					}
				}
			}
			return r, nil
		}),
	)
}

// The only filesystem inputs are fixed filenames below HOME; JSON fields not in
// the decoding structs cannot reach the model. Bound input bytes and list lengths.
func readLabWiki(name string, out any) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return tools.Validation("lab_wiki", "Local wiki unavailable.")
	}
	path := filepath.Join(home, "src", "homeass", "docs", "lab", "wiki", name)
	f, err := os.Open(path)
	if err != nil {
		return tools.Validation("lab_wiki", "Local wiki unavailable.")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (256<<10)+1))
	if err != nil || len(data) > 256<<10 || json.Unmarshal(data, out) != nil {
		return tools.Validation("lab_wiki", "Local wiki invalid or unavailable.")
	}
	return nil
}

func readLabInventory() (labInventory, error) {
	var i labInventory
	if err := readLabWiki("inventory.json", &i); err != nil {
		return i, err
	}
	if len(i.Hosts) > 32 || len(i.Services) > 128 || len(i.Dependencies) > 128 || labDate(i.AssembledOn) == "" || labDate(i.Policy.ObservedOn) == "" {
		return i, tools.Validation("lab_wiki", "Local wiki invalid or exceeds inventory bounds.")
	}
	return i, nil
}

func readLabNetwork() (labNetwork, error) {
	var n labNetwork
	if err := readLabWiki("network.json", &n); err != nil {
		return n, err
	}
	if len(n.Naming.Groups) > 32 || labDate(n.ConfirmedOn) == "" {
		return n, tools.Validation("lab_wiki", "Local wiki invalid or exceeds design bounds.")
	}
	return n, nil
}

func labLookupName(s string) bool { return s != "" && len(s) <= 80 && labToken(s) == s }

func labToken(s string) string {
	if s == "" || len(s) > 80 {
		return ""
	}
	for _, c := range s {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '/' {
			continue
		}
		return ""
	}
	return s
}

func labText(s string) string {
	if len(s) > 80 {
		return ""
	}
	for _, c := range s {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ' ' || c == '-' || c == '/' {
			continue
		}
		return ""
	}
	return s
}

func labDate(s string) string {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return ""
	}
	for i, c := range s {
		if i == 4 || i == 7 {
			continue
		}
		if c < '0' || c > '9' {
			return ""
		}
	}
	return s
}
