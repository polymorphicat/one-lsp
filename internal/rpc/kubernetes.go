package rpc

import (
	"bytes"
	"errors"
	"io"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Decode just the fields that affect endpoint resolution. Secret objects are
// ignored. No Kubernetes client, credentials or cluster access is needed.
type metadata struct {
	Name, Namespace string
	Labels          map[string]string
}

func (m metadata) id() string {
	ns := m.Namespace
	if ns == "" {
		ns = "default"
	}
	return ns + "/" + m.Name
}

type serviceSpec struct {
	Selector map[string]string
	Ports    []struct {
		Port     int
		Protocol string
	}
}

func (s serviceSpec) accepts(port string) bool {
	if port == "" {
		return true
	}
	for _, p := range s.Ports {
		if (p.Protocol == "" || p.Protocol == "TCP") && strconv.Itoa(p.Port) == port {
			return true
		}
	}
	return false
}

type keyRef struct{ Name, Key string }
type container struct {
	Name string
	Env  []struct {
		Name  string
		Value *string
		From  *struct {
			Config *keyRef `yaml:"configMapKeyRef"`
		} `yaml:"valueFrom"`
	}
	From []struct {
		Prefix string
		Config *keyRef `yaml:"configMapRef"`
	} `yaml:"envFrom"`
}
type template struct {
	Metadata metadata
	Spec     struct{ Containers []container }
}
type deployment struct {
	services  map[string]serviceSpec
	workloads map[string]template
	configs   map[string]map[string]string
}

func (d *deployment) decode(data []byte) error {
	if d.services == nil {
		d.services = map[string]serviceSpec{}
		d.workloads = map[string]template{}
		d.configs = map[string]map[string]string{}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var head struct {
			Kind     string
			Metadata metadata
		}
		if err := doc.Decode(&head); err != nil {
			return err
		}
		id := head.Metadata.id()
		switch head.Kind {
		case "Service":
			var obj struct{ Spec serviceSpec }
			if _, dup := d.services[id]; dup {
				return errors.New("duplicate service")
			}
			if err := doc.Decode(&obj); err != nil {
				return err
			}
			d.services[id] = obj.Spec
		case "Deployment", "StatefulSet", "DaemonSet":
			var obj struct{ Spec struct{ Template template } }
			if _, dup := d.workloads[id]; dup {
				return errors.New("ambiguous workload")
			}
			if err := doc.Decode(&obj); err != nil {
				return err
			}
			d.workloads[id] = obj.Spec.Template
		case "ConfigMap":
			var obj struct{ Data map[string]string }
			if _, dup := d.configs[id]; dup {
				return errors.New("duplicate ConfigMap")
			}
			if err := doc.Decode(&obj); err != nil {
				return err
			}
			d.configs[id] = obj.Data
		}
	}
}

func (svc serviceSpec) matches(pod template) bool {
	if len(svc.Selector) == 0 {
		return false
	}
	for key, v := range svc.Selector {
		if label, exists := pod.Metadata.Labels[key]; !exists || v != label {
			return false
		}
	}
	return true
}

func (d *deployment) value(s *service, name string) (string, string, bool) {
	spec := d.workloads[s.Namespace+"/"+s.Workload].Spec
	var selected *container
	for i := range spec.Containers {
		c := &spec.Containers[i]
		if s.Container != "" && c.Name != s.Container {
			continue
		}
		if selected != nil {
			return "", "", false
		}
		selected = c
	}
	if selected == nil {
		return "", "", false
	}
	// Explicit env entries override envFrom. Never fall through an unknown
	// reference to a stale, less-specific default (including Secret refs).
	for i := len(selected.Env) - 1; i >= 0; i-- {
		e := selected.Env[i]
		if e.Name != name {
			continue
		}
		if e.Value != nil {
			return *e.Value, "workload env", true
		}
		if e.From != nil && e.From.Config != nil {
			ref := e.From.Config
			val, ok := d.configs[s.Namespace+"/"+ref.Name][ref.Key]
			return val, "ConfigMap " + ref.Name, ok
		}
		return "", "", false
	}
	for i := len(selected.From) - 1; i >= 0; i-- {
		e := selected.From[i]
		if len(e.Prefix) > len(name) || name[:len(e.Prefix)] != e.Prefix {
			continue
		}
		if e.Config == nil {
			return "", "", false
		}
		values, ok := d.configs[s.Namespace+"/"+e.Config.Name]
		if !ok {
			return "", "", false
		}
		if val, ok := values[name[len(e.Prefix):]]; ok {
			return val, "ConfigMap " + e.Config.Name, true
		}
	}
	return "", "", false
}
