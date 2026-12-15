package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/pravo-systems/pravo/internal/env"
	"github.com/pravo-systems/pravo/internal/protect"
	"github.com/pravo-systems/pravo/internal/tfplugin/tfplugin5"
	"github.com/pravo-systems/pravo/internal/tfplugin/tfplugin6"
)

// Handshake is the go-plugin handshake OpenTofu providers expect.
var Handshake = goplugin.HandshakeConfig{
	MagicCookieKey:   "TF_PLUGIN_MAGIC_COOKIE",
	MagicCookieValue: "d602bf8f470bc67ca7faa0386276bbdd4330efaf76d1a219cb4d6991ca9872b2",
}

const maxMessageSize = 256 << 20

type grpcPlugin struct {
	goplugin.NetRPCUnsupportedPlugin
	version int
}

func (g *grpcPlugin) GRPCServer(*goplugin.GRPCBroker, *grpc.Server) error {
	return errors.New("pravo is a plugin client only")
}

func (g *grpcPlugin) GRPCClient(ctx context.Context, broker *goplugin.GRPCBroker, conn *grpc.ClientConn) (interface{}, error) {
	switch g.version {
	case 5:
		return &v5{c: tfplugin5.NewProviderClient(conn)}, nil
	case 6:
		return &v6{c: tfplugin6.NewProviderClient(conn)}, nil
	}
	return nil, fmt.Errorf("unsupported protocol version %d", g.version)
}

// Logger returns the hclog logger used for plugin processes. levelName (the
// command line passes $PRAVO_LOG) selects the level (trace, debug, info, warn,
// error); by default provider logs are not shown, since diagnostics are
// reported through the CLI.
func Logger(levelName string) hclog.Logger {
	level := hclog.LevelFromString(levelName)
	if level == hclog.NoLevel {
		level = hclog.Off
	}
	return hclog.New(&hclog.LoggerOptions{Name: "plugin", Level: level, Output: maskWriter{os.Stderr}, Color: hclog.AutoColor})
}

// providerEnv is the environment of a provider: the one of the process, without
// the variables that hold an identity or its passphrase, and the cookie of the
// handshake. A provider is code that pravo did not write and has no use for the
// key that opens the state.
func providerEnv(environ []string) []string {
	return append(quietSDK(protect.ScrubEnv(environ)), "TF_PLUGIN_MAGIC_COOKIE="+Handshake.MagicCookieValue)
}

// sdkLogs are the loggers of the provider SDKs. Without a setting they write trace lines that pravo
// throws away unless it was asked for the log of the providers, and a provider that writes thousands
// of them spends a visible part of an apply on it.
var sdkLogs = []string{"TF_LOG_SDK", "TF_LOG_SDK_PROTO", "TF_LOG_SDK_FRAMEWORK", "TF_LOG_SDK_HELPER_SCHEMA", "TF_LOG_SDK_MUX"}

// quietSDK turns the SDK loggers off, unless the log of the providers is wanted (PRAVO_LOG) or the
// person who runs pravo has set the logger.
func quietSDK(environ []string) []string {
	set := map[string]bool{}
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case k == "PRAVO_LOG" && v != "":
			return environ
		case k == "TF_LOG" && v != "", strings.HasPrefix(k, "TF_LOG_"):
			set[k] = true
		}
	}
	if set["TF_LOG"] || set["TF_LOG_SDK"] {
		return environ // the sub-loggers follow the level that was set
	}
	for _, k := range sdkLogs {
		if !set[k] {
			environ = append(environ, k+"=off")
		}
	}
	return environ
}

// Start launches the provider binary at path and negotiates the protocol.
// The returned Provider must be closed with Close.
func Start(path string, logger hclog.Logger, e env.Env) (Provider, error) {
	return StartWith(path, logger, e, nil)
}

// StartWith is Start with extra variables in the environment of the provider, after the ones every provider gets.
// The provider is given the environment e, without the variables that hold an identity.
func StartWith(path string, logger hclog.Logger, e env.Env, extraEnv []string) (Provider, error) {
	return startCommand([]string{path}, logger, e, extraEnv, nil, nil)
}

// StartSandboxed is StartWith for a provider that a launcher starts: argv is the command of the launcher, which ends
// with the path of the provider. keep chooses, of the environment of pravo, the variables the provider is given. after
// runs once, when the process is gone, whether the provider started or not.
func StartSandboxed(argv []string, logger hclog.Logger, e env.Env, extraEnv []string, keep func([]string) []string, after func()) (Provider, error) {
	return startCommand(argv, logger, e, extraEnv, keep, after)
}

func startCommand(argv []string, logger hclog.Logger, e env.Env, extraEnv []string, keep func([]string) []string, after func()) (Provider, error) {
	if logger == nil {
		logger = Logger(e.Get("PRAVO_LOG"))
	}
	path := argv[len(argv)-1] // the provider, last in the command of a launcher too
	cmd := exec.Command(argv[0], argv[1:]...)
	guardChild(cmd)
	environ := e.Environ()
	if keep != nil {
		environ = keep(environ)
	}
	cmd.Env = append(providerEnv(environ), extraEnv...)
	client := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig: Handshake,
		VersionedPlugins: map[int]goplugin.PluginSet{
			5: {"provider": &grpcPlugin{version: 5}},
			6: {"provider": &grpcPlugin{version: 6}},
		},
		Cmd:              cmd,
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		AutoMTLS:         true,
		Managed:          true,
		// cmd.Env is the whole environment of the provider: without this go-plugin adds the
		// environment of the process again, and the variables that providerEnv withholds
		// would reach the provider after all.
		SkipHostEnv: true,
		Logger:      logger,
		GRPCDialOptions: []grpc.DialOption{
			grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessageSize), grpc.MaxCallSendMsgSize(maxMessageSize)),
		},
	})
	rpc, err := client.Client()
	unwatch := func() {}
	if cmd.Process != nil {
		unwatch = watchChild(cmd)
	}
	var once sync.Once
	kill := func() {
		unwatch()
		client.Kill()
		killGroup(cmd)
		if after != nil {
			once.Do(after)
		}
	}
	if err != nil {
		kill()
		return nil, fmt.Errorf("starting provider %s: %w (if the file is damaged, for instance by an interrupted install, delete it and run \"pravo init\")", path, err)
	}
	raw, err := rpc.Dispense("provider")
	if err != nil {
		kill()
		return nil, fmt.Errorf("dispensing provider %s: %w", path, err)
	}
	switch p := raw.(type) {
	case *v5:
		p.close = kill
		return p, nil
	case *v6:
		p.close = kill
		return p, nil
	}
	kill()
	return nil, fmt.Errorf("unexpected plugin type %T", raw)
}

// CleanupClients kills all managed plugin processes.
func CleanupClients() { goplugin.CleanupClients() }
