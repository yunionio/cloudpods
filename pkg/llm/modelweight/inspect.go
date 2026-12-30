package modelweight

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"yunion.io/x/pkg/errors"
)

var (
	trainingStateFilePattern = regexp.MustCompile(`^(training_args\.bin|optimizer\.(pt|bin)|(scheduler|scaler)\.pt|rng_state(_\d+)?\.pth)$`)
)

// Result reports the bytes of one model weight set, excluding duplicate
// formats and training state files.
type Result struct {
	WeightBytes int64
}

type weightFile struct {
	name string
	size int64
}

func isWeightFileName(name string) bool {
	return strings.HasSuffix(name, ".safetensors") ||
		strings.HasSuffix(name, ".bin") ||
		strings.HasSuffix(name, ".pt") ||
		strings.HasSuffix(name, ".pth")
}

func sumWeightFileSizes(files []weightFile) int64 {
	sizes := make(map[string]int64, len(files))
	for _, file := range files {
		if !isWeightFileName(file.name) || trainingStateFilePattern.MatchString(file.name) {
			continue
		}
		sizes[file.name] = file.size
	}
	hasOtherSafetensors := false
	for name := range sizes {
		if strings.HasSuffix(name, ".safetensors") && name != "consolidated.safetensors" {
			hasOtherSafetensors = true
			break
		}
	}
	if hasOtherSafetensors {
		delete(sizes, "consolidated.safetensors")
	}
	hasSafetensors := false
	for name := range sizes {
		if strings.HasSuffix(name, ".safetensors") {
			hasSafetensors = true
			break
		}
	}
	var total int64
	for name, size := range sizes {
		if hasSafetensors && strings.HasSuffix(name, ".bin") {
			continue
		}
		total += size
	}
	return total
}

func diffusersWeightVariant(name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if idx := strings.Index(stem, "."); idx >= 0 {
		return stem[idx+1:]
	}
	return ""
}

func sumDiffusionComponentWeightSizes(files []weightFile) int64 {
	variants := map[string][]weightFile{}
	for _, file := range files {
		name := file.name
		if strings.Contains(name, "/") || strings.HasPrefix(name, "openvino_") ||
			trainingStateFilePattern.MatchString(name) || !isWeightFileName(name) {
			continue
		}
		variant := diffusersWeightVariant(name)
		variants[variant] = append(variants[variant], file)
	}
	if group, ok := variants[""]; ok {
		return sumWeightFileSizes(group)
	}
	var maxTotal int64
	for _, group := range variants {
		if total := sumWeightFileSizes(group); total > maxTotal {
			maxTotal = total
		}
	}
	return maxTotal
}

func listLocalWeightFiles(dir string) ([]weightFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]weightFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".part.state") {
			return nil, errors.Errorf("unfinished model download file: %s", name)
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Stat(filepath.Join(dir, name))
			if err != nil || !target.Mode().IsRegular() {
				continue
			}
			out = append(out, weightFile{name: name, size: target.Size()})
			continue
		}
		if info.Mode().IsRegular() {
			out = append(out, weightFile{name: name, size: info.Size()})
		}
	}
	return out, nil
}

func checkUnfinishedDownload(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".part.state") {
			rel, _ := filepath.Rel(root, path)
			return errors.Errorf("unfinished model download file: %s", filepath.ToSlash(rel))
		}
		return nil
	})
}

func inspectDiffusionComponents(root string) (int64, error) {
	indexPath := filepath.Join(root, "model_index.json")
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return 0, errors.Wrapf(err, "parse %s", indexPath)
	}
	var total int64
	for component := range raw {
		if strings.HasPrefix(component, "_") {
			continue
		}
		cleaned := filepath.Clean(component)
		if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) ||
			cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			continue
		}
		componentDir := filepath.Join(root, cleaned)
		info, err := os.Stat(componentDir)
		if err != nil || !info.IsDir() {
			continue
		}
		files, err := listLocalWeightFiles(componentDir)
		if err != nil {
			return 0, err
		}
		total += sumDiffusionComponentWeightSizes(files)
	}
	return total, nil
}

// InspectDir resolves a local model directory, rejects unfinished downloads,
// and returns the size of one selected model weight set. Diffusers layouts
// declared by model_index.json are sized by pipeline component and variant.
func InspectDir(dir string) (Result, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return Result{}, errors.Error("empty local model path")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Result{}, errors.Wrapf(err, "resolve local model path %s", dir)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return Result{}, errors.Wrapf(err, "stat local model path %s", resolved)
	}
	if !info.IsDir() {
		return Result{}, errors.Errorf("local model path %s is not a directory", resolved)
	}
	if err := checkUnfinishedDownload(resolved); err != nil {
		return Result{}, err
	}
	if _, err := os.Stat(filepath.Join(resolved, "model_index.json")); err == nil {
		if total, err := inspectDiffusionComponents(resolved); err != nil {
			return Result{}, err
		} else if total > 0 {
			return Result{WeightBytes: total}, nil
		}
	}
	files, err := listLocalWeightFiles(resolved)
	if err != nil {
		return Result{}, err
	}
	total := sumWeightFileSizes(files)
	if total <= 0 {
		return Result{}, errors.Errorf("local model directory %s has no model weight files", resolved)
	}
	return Result{WeightBytes: total}, nil
}
