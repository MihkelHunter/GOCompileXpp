package xppc

import "path/filepath"

// ProjectInfo describes a project folder for other commands.
type ProjectInfo struct {
	Name     string
	Output   string   // path of the built .xpo
	Elements []string // element folders under src, e.g. "Classes/MyClass"
}

// LoadProjectInfo reads xppproj.json and lists the element folders on disk.
func LoadProjectInfo(dir string) (*ProjectInfo, error) {
	proj, err := loadProject(dir)
	if err != nil {
		return nil, err
	}
	els, err := discoverElements(filepath.Join(dir, "src"))
	if err != nil {
		return nil, err
	}
	output := proj.output
	if output == "" {
		output = "build/" + proj.name + ".xpo"
	}
	return &ProjectInfo{Name: proj.name, Output: filepath.Join(dir, output), Elements: els}, nil
}
