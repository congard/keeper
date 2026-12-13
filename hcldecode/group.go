package hcldecode

import (
	"fmt"
	"keeper/pkg/logger"
	"keeper/plugin"
	"log/slog"
	"os"
	"reflect"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

type RunnerFactory func() plugin.Runner

type GroupConfig struct {
	plugin.GroupConfig
	RunnerFactory       RunnerFactory
	AllowUnknownPlugins bool
	PluginRegistry      *plugin.Registry
}

func DefaultRunnerFactory() plugin.Runner {
	return plugin.DefaultRunner()
}

// BuildGroup decodes source into a plugin group. Diagnostics report problems
// with the configuration; caller misuse panics.
func BuildGroup(source string, config GroupConfig) (*plugin.Group, hcl.Diagnostics) {
	return BuildGroupFromSource([]byte(source), "config.hcl", config)
}

func BuildGroupFromFile(path string, config GroupConfig) (*plugin.Group, hcl.Diagnostics) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, hcl.Diagnostics{&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Failed to read configuration file",
			Detail:   err.Error(),
			Subject:  &hcl.Range{Filename: path},
		}}
	}
	return BuildGroupFromSource(data, path, config)
}

func BuildGroupFromSource(source []byte, filename string, config GroupConfig) (*plugin.Group, hcl.Diagnostics) {
	file, diags := hclsyntax.ParseConfig(source, filename, hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		return nil, diags
	}

	syntaxBody := file.Body.(*hclsyntax.Body)

	if config.RunnerFactory == nil {
		config.RunnerFactory = DefaultRunnerFactory
	}
	if config.PluginRegistry == nil {
		config.PluginRegistry = plugin.GlobalRegistry
	}

	loaders, err := config.PluginRegistry.RegisteredLoaders()
	if err != nil {
		panic(fmt.Sprintf("hcldecode: failed to load registered plugins: %v", err))
	}

	group := plugin.NewGroup(config.GroupConfig)

	groupDiags := buildGroupFromBlocks(group, &config, syntaxBody.Blocks, loaders, nil, false)
	if groupDiags.HasErrors() {
		logger.LogIfError(group.Close(), logger.WithDescription("closing partially-built group"))
		return nil, groupDiags
	}

	return group, append(diags, groupDiags...)
}

func buildGroupFromBlocks(
	group *plugin.Group,
	config *GroupConfig,
	blocks hclsyntax.Blocks,
	loaders plugin.Entries,
	parent plugin.Plugin,
	isParentPartial bool,
) hcl.Diagnostics {
	mappedLoaders := make(map[string]*plugin.Entry)
	for _, entry := range loaders {
		mappedLoaders[entry.Loader().Name()] = entry
	}

	var diags hcl.Diagnostics

	for _, block := range blocks {
		loaderEntry, exists := mappedLoaders[block.Type]
		if !exists && !isParentPartial {
			severity := hcl.DiagError
			if config.AllowUnknownPlugins {
				severity = hcl.DiagWarning
			}
			diags = append(diags, &hcl.Diagnostic{
				Severity: severity,
				Summary:  "Unknown plugin block",
				Detail: fmt.Sprintf(
					"There is no plugin named %q. Check the block type or register the plugin before loading the configuration.",
					block.Type,
				),
				Subject: &block.TypeRange,
			})
			continue
		} else if !exists {
			slog.Debug("skipping unknown block in partial parent",
				slog.String("block", block.Type),
				slog.String("range", block.TypeRange.String()),
			)
			continue
		}

		loader := loaderEntry.Loader()
		cfgSchema := loader.ConfigSchema()
		cfgSchemaTy := reflect.TypeOf(cfgSchema)

		if cfgSchemaTy == nil || cfgSchemaTy.Kind() != reflect.Pointer || cfgSchemaTy.Elem().Kind() != reflect.Struct {
			panic(fmt.Sprintf(
				"hcldecode: plugin %q config schema must be a pointer to struct, not %T",
				loader.Name(), cfgSchema,
			))
		}

		labelDiags := DecodeLabels(cfgSchema, block.AsHCLBlock())
		diags = append(diags, labelDiags...)
		if labelDiags.HasErrors() {
			continue
		}

		decodeDiags := gohcl.DecodeBody(block.Body, nil, cfgSchema)
		diags = append(diags, decodeDiags...)
		if decodeDiags.HasErrors() {
			continue
		}

		loadedPlugin, err := loader.Load(cfgSchema, parent)
		if err != nil {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Failed to load plugin %q", loader.Name()),
				Detail:   err.Error(),
				Subject:  &block.TypeRange,
			})
			continue
		}
		group.Add(loadedPlugin, config.RunnerFactory())

		childBlocks, partial := removeLoadedBlocks(cfgSchemaTy.Elem(), block.Body.Blocks)
		childDiags := buildGroupFromBlocks(group, config, childBlocks, loaderEntry.Children(), loadedPlugin, partial)
		diags = append(diags, childDiags...)
		if childDiags.HasErrors() {
			continue
		}
	}

	return diags
}

func removeLoadedBlocks(ty reflect.Type, blocks hclsyntax.Blocks) (b hclsyntax.Blocks, partial bool) {
	tyBlockNames := make(map[string]struct{})
	for i := 0; i < ty.NumField(); i++ {
		f := ty.Field(i)
		name, kind := splitTag(f.Tag.Get("hcl"))
		switch kind {
		case tagKindBlock:
			tyBlockNames[name] = struct{}{}
		case tagKindRemain:
			return blocks, true
		}
	}

	var processedBlocks hclsyntax.Blocks
	for _, block := range blocks {
		if _, exists := tyBlockNames[block.Type]; !exists {
			processedBlocks = append(processedBlocks, block)
		}
	}
	return processedBlocks, false
}
