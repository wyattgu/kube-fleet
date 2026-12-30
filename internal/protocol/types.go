package protocol

type Spec struct {
	CRDChart     string `json:"crdChart,omitempty" yaml:"crdChart,omitempty"`
	Version      string `json:"version" yaml:"version,omitempty"`
	AptVersion   string `json:"aptVersion" yaml:"aptVersion,omitempty"`
	Endpoint     string `json:"endpoint" yaml:"endpoint,omitempty"`
	Network      string `json:"network" yaml:"network,omitempty"`
	PodCIDR      string `json:"podCIDR" yaml:"podCIDR,omitempty"`
	ServiceCIDR  string `json:"serviceCIDR" yaml:"serviceCIDR,omitempty"`
	Chart        string `json:"chart" yaml:"chart,omitempty"`
	Values       string `json:"values" yaml:"values,omitempty"`
	ReplaceProxy bool   `json:"replaceProxy" yaml:"replaceProxy,omitempty"`
}
type Task struct {
	Digest   string   `json:"digest,omitempty"`
	Profile  string   `json:"profile,omitempty" yaml:"profile,omitempty"`
	Packages []string `json:"packages,omitempty" yaml:"packages,omitempty"`
	ID       string   `json:"id" yaml:"id,omitempty"`
	Kind     string   `json:"kind" yaml:"kind,omitempty"`
	Spec     Spec     `json:"spec" yaml:"spec,omitempty"`
	Name     string   `json:"name" yaml:"name,omitempty"`
	IP       string   `json:"ip" yaml:"ip,omitempty"`
	Token    string   `json:"token,omitempty" yaml:"token,omitempty"`
	CertKey  string   `json:"certKey,omitempty" yaml:"certKey,omitempty"`
	CAHash   string   `json:"caHash,omitempty" yaml:"caHash,omitempty"`
}

type Node struct {
	Name string `json:"name" yaml:"name,omitempty"`
	IP   string `json:"ip" yaml:"ip,omitempty"`
	Role string `json:"role" yaml:"role,omitempty"`
}
