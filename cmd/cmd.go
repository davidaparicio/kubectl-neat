package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"sigs.k8s.io/yaml"
)

var outputFormat *string
var inputFile *string
var removePaths *[]string

func init() {
	outputFormat = rootCmd.PersistentFlags().StringP("output", "o", "yaml", "output format: yaml or json")
	removePaths = rootCmd.PersistentFlags().StringArray("remove", nil, "path of another field to remove, such as spec.clusterIP (can be repeated)")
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
kubectl neat -f ./my-pod.json --output yaml
kubectl neat -f ./my-service.yaml --remove spec.clusterIP --remove spec.ipFamilies`,
	RunE: func(cmd *cobra.Command, args []string) error {
		var in []byte
		var err error
		outFormat := *outputFormat
		if !cmd.Flag("output").Changed {
			outFormat = "same"
		} else if err := validateOutputFormat(outFormat); err != nil {
			return err
		}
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
		return printNeat(cmd, in, outFormat, *removePaths)
	},
}

// printNeat prints 'in' neated, without the fields at removePaths, and warns about the paths that matched nothing
func printNeat(cmd *cobra.Command, in []byte, outputFormat string, removePaths []string) error {
	var remove []*Removal
	for _, path := range removePaths {
		remove = append(remove, &Removal{Path: path})
	}
	out, err := NeatYAMLOrJSON(in, outputFormat, remove...)
	if err != nil {
		return err
	}
	cmd.Print(string(out))
	for _, r := range remove {
		if !r.Found {
			cmd.PrintErrf("Warning: --remove %s matched nothing. Check the spelling, and escape the dots inside a key with a backslash\n", r.Path)
		}
	}
	return nil
}

func validateOutputFormat(format string) error {
	if format != "yaml" && format != "json" {
		return fmt.Errorf("invalid output format %q, must be yaml or json", format)
	}
	return nil
}

// isTerminal tells if a person is expected to type the input. Being a character device is not enough: so is /dev/null
var isTerminal = func(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

var kubectl string = "kubectl"

var getCmd = &cobra.Command{
	Use:   "get",
	Short: "Run kubectl get and neat its output",
	Example: `kubectl neat get -- pod mypod -oyaml
kubectl neat get -- svc -n default myservice --output json
kubectl neat get --remove spec.clusterIP svc myservice`,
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
		if len(bytes.TrimSpace(kres)) == 0 {
			return nil // nothing was found, and --ignore-not-found makes it a success
		}
		return printNeat(cmd, kres, getArgs.output, getArgs.remove)
	},
}

// getArgs is the parsed command line of the get subcommand
type getArgs struct {
	kubectl []string // arguments to pass to kubectl get
	output  string   // our output format: yaml or json
	remove  []string // paths of more fields to remove
	help    bool
}

// parseGetArgs splits the arguments of the get subcommand between kubectl-neat and kubectl.
// Before the -- (or if there isn't one), the output, remove and help flags are ours and the rest is kubectl's.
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
		if path, hasValue := strings.CutPrefix(arg, "--remove="); !afterDash && (hasValue || arg == "--remove") {
			if !hasValue {
				if i++; i == len(args) {
					return res, errors.New("flag needs an argument: --remove")
				}
				path = args[i]
			}
			res.remove = append(res.remove, path)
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
		if err := validateOutputFormat(value); err != nil {
			return res, err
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

// splitJSON splits a stream of json documents
func splitJSON(in []byte) ([][]byte, error) {
	var docs [][]byte
	decoder := json.NewDecoder(bytes.NewReader(in))
	for {
		var doc json.RawMessage
		err := decoder.Decode(&doc)
		if err == io.EOF {
			return docs, nil
		}
		if err != nil {
			err = fmt.Errorf("invalid json: %w", err)
			if len(docs) > 0 {
				err = fmt.Errorf("document %d: %w", len(docs)+1, err)
			}
			return nil, err
		}
		docs = append(docs, doc)
	}
}

// validPath matches keys separated by dots. The characters that have a meaning in a path must be escaped with a backslash
var validPath = regexp.MustCompile(`^([^][{}*?#|@.\\]|\\.)+(\.([^][{}*?#|@.\\]|\\.)+)*$`)

var errNoDocument = errors.New("there is no Kubernetes resource in the input, it is empty")

// NeatYAMLOrJSON converts 'in' to json if needed, invokes neat, and converts back if needed according the the outputFormat argument: yaml/json/same
// if 'in' has multiple documents, each is neated separately. Every document of the output ends with a newline.
// remove has more fields to remove, see Neat.
func NeatYAMLOrJSON(in []byte, outputFormat string, remove ...*Removal) (out []byte, err error) {
	for _, r := range remove {
		if !validPath.MatchString(r.Path) {
			return nil, fmt.Errorf(`invalid path to remove %q, it must be like spec.clusterIP or metadata.annotations.example\.com/build`, r.Path)
		}
	}
	var docs [][]byte
	itsYaml := !isJSON(in)
	if itsYaml {
		docs = splitYAML(in)
	} else {
		docs, err = splitJSON(in)
		if err != nil {
			return nil, err
		}
	}
	toYaml := outputFormat == "yaml" || (outputFormat == "same" && itsYaml)
	for i, doc := range docs {
		neat, err := neatDocument(doc, itsYaml, toYaml, remove)
		if err != nil {
			if len(docs) > 1 {
				err = fmt.Errorf("document %d: %w", i+1, err)
			}
			return nil, err
		}
		if neat == nil {
			continue
		}
		if toYaml && len(out) > 0 {
			out = append(out, "---\n"...)
		}
		out = append(out, neat...)
	}
	if len(out) == 0 {
		return nil, errNoDocument
	}
	return out, nil
}

// neatDocument neats a single document. The result is nil if the document is null
func neatDocument(in []byte, itsYaml bool, toYaml bool, remove []*Removal) (out []byte, err error) {
	if itsYaml {
		in, err = yaml.YAMLToJSON(in)
		if err != nil {
			return nil, fmt.Errorf("error converting from yaml to json : %v", err)
		}
	}
	if string(in) == "null" {
		return nil, nil
	}

	outjson, err := Neat(string(in), remove...)
	if err != nil {
		return nil, fmt.Errorf("error neating : %v", err)
	}
	if !toYaml {
		return []byte(outjson + "\n"), nil
	}
	// this ends with a newline already. any others are part of the last value, so they can't be trimmed
	out, err = yaml.JSONToYAML([]byte(outjson))
	if err != nil {
		return nil, fmt.Errorf("error converting from json to yaml : %v", err)
	}
	return out, nil
}
