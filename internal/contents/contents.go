// Package contents lists what is in a support bundle: the volumes, and the
// log files that the tool can read.
package contents

import (
	"errors"
	"io/fs"

	"github.com/c3y1huang/longhorn-timeline/internal/bundle"
	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source"
	"github.com/c3y1huang/longhorn-timeline/internal/source/instancemanager"
	"github.com/c3y1huang/longhorn-timeline/internal/source/kernel"
	"github.com/c3y1huang/longhorn-timeline/internal/source/manager"
	"github.com/c3y1huang/longhorn-timeline/internal/source/spdk"
)

// metadataFile is the file at the bundle root that describes the bundle.
const metadataFile = "metadata.yaml"

// Contents is what a support bundle contains.
type Contents struct {
	LonghornVersion   string `json:"longhornVersion,omitempty"`   // for example v1.13.1
	KubernetesVersion string `json:"kubernetesVersion,omitempty"` // for example v1.37.2+k3s1

	// CollectedAt is the time when the collection of the bundle began, as
	// the bundle writes it, for example 2026-11-25T07:33:32Z. The logs in
	// the bundle end shortly after this time.
	CollectedAt string `json:"collectedAt,omitempty"`

	Volumes []resolve.VolumeSummary `json:"volumes"`

	// LogSources has one entry for each kind of log: the longhorn-manager
	// logs, the kernel logs, the instance-manager logs, and the spdk_tgt
	// logs. An entry lists the files in the bundle, also the ones that the
	// tool does not read.
	//
	// The show command does not read the spdk_tgt logs yet.
	LogSources []source.Logs `json:"logSources"`
}

// Build reads the bundle and returns its contents.
//
// The lists in the result are never nil, so that they print as an empty
// list in JSON.
func Build(b *bundle.Bundle) (*Contents, error) {
	c := &Contents{}

	var metadata struct {
		KubernetesVersion string `yaml:"kubernetesversion"`
		CreatedAt         string `yaml:"bundlecreatedat"`
	}
	// A bundle without the file has no Kubernetes version and no time.
	if err := b.ReadYAML(metadataFile, &metadata); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	c.KubernetesVersion, c.CollectedAt = metadata.KubernetesVersion, metadata.CreatedAt

	var err error
	if c.LonghornVersion, err = resolve.LonghornVersion(b); err != nil {
		return nil, err
	}
	if c.Volumes, err = resolve.Volumes(b); err != nil {
		return nil, err
	}

	managerFiles, err := manager.LogFiles(b)
	if err != nil {
		return nil, err
	}
	managerLogs := source.Logs{Source: event.SourceManager, Files: []source.LogFile{}}
	for _, f := range managerFiles {
		managerLogs.Files = append(managerLogs.Files, source.LogFile{Path: f.Path, Node: f.Node})
	}

	kernelFiles, err := kernel.LogFiles(b)
	if err != nil {
		return nil, err
	}
	kernelLogs := source.Logs{Source: event.SourceKernel, Files: []source.LogFile{}}
	for _, f := range kernelFiles {
		kernelLogs.Files = append(kernelLogs.Files, source.LogFile{Path: f.Path, Node: f.Node, Skip: string(f.Skip)})
	}

	imFiles, err := instancemanager.LogFiles(b)
	if err != nil {
		return nil, err
	}
	imLogs := source.Logs{Source: event.SourceIM, Files: []source.LogFile{}}
	for _, f := range imFiles {
		imLogs.Files = append(imLogs.Files, source.LogFile{Path: f.Path, Node: f.Node, Skip: f.Skip})
	}

	spdkFiles, err := spdk.LogFiles(b)
	if err != nil {
		return nil, err
	}
	spdkLogs := source.Logs{Source: event.SourceSPDK, Files: []source.LogFile{}}
	for _, f := range spdkFiles {
		spdkLogs.Files = append(spdkLogs.Files, source.LogFile{Path: f.Path, Node: f.Node})
	}

	c.LogSources = []source.Logs{managerLogs, kernelLogs, imLogs, spdkLogs}
	return c, nil
}
