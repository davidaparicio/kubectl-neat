package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode"

	"github.com/ghodss/yaml"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var outputFormat *string
var inputFile *string

func init() {
	outputFormat = rootCmd.PersistentFlags().StringP("output", "o", "yaml", "output format: yaml or json")
	inputFile = rootCmd.Flags().StringP("file", "f", "-", "file path to neat, or - to read from stdin")
	rootCmd.SetOut(os.Stdout)
	rootCmd.SetErr(os.Stderr)
	_ = rootCmd.MarkFlagFilename("file")
	rootCmd.AddCommand(getCmd)
	rootCmd.AddCommand(versionCmd)
}

// Execute is the entry point for the command package
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

var rootCmd = &cobra.Command{
	Use: "kubectl-neat",
	Example: `kubectl get pod mypod -o yaml | kubectl neat
kubectl get pod mypod -oyaml | kubectl neat -o json
kubectl neat -f - <./my-pod.json
kubectl neat -f ./my-pod.json
kubectl neat -f ./my-pod.json --output yaml`,
	RunE: func(cmd *cobra.Command, args []string) error {
		var in, out []byte
		var err error
		if *inputFile == "-" {
			stdin := cmd.InOrStdin()
			if !cmd.Flag("file").Changed && isTerminal(stdin) {
				return cmd.Help()
			}
			in, err = io.ReadAll(stdin)
			if err != nil {
				return err
			}
		} else {
			in, err = os.ReadFile(*inputFile)
			if err != nil {
				return err
			}
		}
		// from here on errors are not about how the command was used
		cmd.SilenceUsage = true
		outFormat := *outputFormat
		if !cmd.Flag("output").Changed {
			outFormat = "same"
		}
		out, err = NeatYAMLOrJSON(in, outFormat)
		if err != nil {
			return err
		}
		cmd.Print(string(out))
		return nil
	},
}

// isTerminal tells if a person is expected to type the input. Being a character device is not enough: so is /dev/null
var isTerminal = func(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

var kubectl string = "kubectl"

var getCmd = &cobra.Command{
	Use: "get",
	Example: `kubectl neat get -- pod mypod -oyaml
kubectl neat get -- svc -n default myservice --output json`,
	// kubectl get's flags are unknown to us, and cobra would silently drop them. so take everything as is
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		getArgs, err := parseGetArgs(args)
		if err != nil {
			return err
		}
		if getArgs.help {
			return cmd.Help()
		}
		// from here on errors are not about how the command was used
		cmd.SilenceUsage = true

		//the desired kubectl get output is always json, unless it was explicitly set by the user after the --, in which case the arg is overridden since it comes later
		cmdArgs := append([]string{"get", "-o", "json"}, getArgs.kubectl...)
		kubectlCmd := exec.Command(kubectl, cmdArgs...)
		// kubectl's warnings and errors go directly to the user, they must not be mixed with the resource
		kubectlCmd.Stderr = cmd.ErrOrStderr()
		kres, err := kubectlCmd.Output()
		if err != nil {
			return fmt.Errorf("error invoking kubectl as %v %v", kubectlCmd.Args, err)
		}
		out, err := NeatYAMLOrJSON(kres, getArgs.output)
		if err != nil {
			return err
		}
		cmd.Println(string(out))
		return nil
	},
}

// getArgs is the parsed command line of the get subcommand
type getArgs struct {
	kubectl []string // arguments to pass to kubectl get
	output  string   // our output format: yaml or json
	help    bool
}

// parseGetArgs splits the arguments of the get subcommand between kubectl-neat and kubectl.
// Before the -- (or if there isn't one), the output and help flags are ours and the rest is kubectl's.
// After it everything is kubectl's, but if we weren't given an output format and kubectl was asked for json, use json too.
func parseGetArgs(args []string) (getArgs, error) {
	var res getArgs
	var kubectlOutput string
	afterDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" && !afterDash {
			afterDash = true
			continue
		}
		if !afterDash && (arg == "-h" || arg == "--help") {
			res.help = true
			continue
		}
		value, isOutput := "", true
		switch {
		case arg == "-o" || arg == "--output":
			if i+1 < len(args) {
				value = args[i+1]
			}
		case strings.HasPrefix(arg, "--output="):
			value = strings.TrimPrefix(arg, "--output=")
		case strings.HasPrefix(arg, "-o"):
			value = strings.TrimPrefix(strings.TrimPrefix(arg, "-o"), "=")
		default:
			isOutput = false
		}
		if afterDash {
			res.kubectl = append(res.kubectl, arg)
			if isOutput {
				kubectlOutput = value
			}
			continue
		}
		if !isOutput {
			res.kubectl = append(res.kubectl, arg)
			continue
		}
		if value != "yaml" && value != "json" {
			return res, fmt.Errorf("invalid output format %q, must be yaml or json", value)
		}
		res.output = value
		if arg == "-o" || arg == "--output" {
			i++ // the value was consumed
		}
	}
	if res.output == "" {
		res.output = "yaml"
		if kubectlOutput == "json" {
			res.output = "json"
		}
	}
	return res, nil
}

// populated by goreleaser
var (
	Version = "v0.0.0+unknown"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print kubectl-neat version",
	Long:  "Print the version of kubectl-neat",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("kubectl-neat version: %s\n", Version)
	},
}

func isJSON(s []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeftFunc(s, unicode.IsSpace), []byte{'{'})
}

// splitYAML splits a yaml stream to its documents, leaving out the empty ones
func splitYAML(in []byte) [][]byte {
	var docs [][]byte
	var cur []byte
	hasContent := false
	flush := func() {
		if hasContent {
			docs = append(docs, cur)
		}
		cur, hasContent = nil, false
	}
	for _, line := range bytes.SplitAfter(in, []byte("\n")) {
		content := bytes.TrimSpace(line)
		// markers are only valid at the beginning of a line, and can be followed by a comment or by content
		if isYAMLMarker(line, "---") {
			flush()
			content = bytes.TrimSpace(line[3:])
		} else if isYAMLMarker(line, "...") {
			flush()
			continue
		}
		if len(content) > 0 && content[0] != '#' && line[0] != '%' {
			hasContent = true
		}
		cur = append(cur, line...)
	}
	flush()
	return docs
}

func isYAMLMarker(line []byte, marker string) bool {
	return bytes.HasPrefix(line, []byte(marker)) && (len(line) == 3 || unicode.IsSpace(rune(line[3])))
}

// NeatYAMLOrJSON converts 'in' to json if needed, invokes neat, and converts back if needed according the the outputFormat argument: yaml/json/same
// if 'in' has multiple yaml documents, each is neated separately
func NeatYAMLOrJSON(in []byte, outputFormat string) (out []byte, err error) {
	if isJSON(in) {
		return neatDocument(in, false, outputFormat)
	}
	docs := splitYAML(in)
	if len(docs) == 0 {
		docs = [][]byte{in}
	}
	separator := "---\n"
	if outputFormat == "json" {
		separator = "\n"
	}
	for i, doc := range docs {
		neat, err := neatDocument(doc, true, outputFormat)
		if err != nil {
			if len(docs) > 1 {
				err = fmt.Errorf("document %d: %w", i+1, err)
			}
			return nil, err
		}
		if i > 0 {
			out = append(out, separator...)
		}
		out = append(out, neat...)
	}
	return out, nil
}

func neatDocument(in []byte, itsYaml bool, outputFormat string) (out []byte, err error) {
	var injson, outjson string
	if itsYaml {
		injsonbytes, err := yaml.YAMLToJSON(in)
		if err != nil {
			return nil, fmt.Errorf("error converting from yaml to json : %v", err)
		}
		injson = string(injsonbytes)
	} else {
		injson = string(in)
	}

	outjson, err = Neat(injson)
	if err != nil {
		return nil, fmt.Errorf("error neating : %v", err)
	}

	if outputFormat == "yaml" || (outputFormat == "same" && itsYaml) {
		out, err = yaml.JSONToYAML([]byte(outjson))
		if err != nil {
			return nil, fmt.Errorf("error converting from json to yaml : %v", err)
		}
	} else {
		out = []byte(outjson)
	}
	return
}
