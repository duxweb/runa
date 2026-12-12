//go:build rabbitmqintegration && (linux || darwin)

package amqp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/duxweb/runa/queue"
	amqp091 "github.com/rabbitmq/amqp091-go"
)

// This drill always creates its own cluster. It never accepts a target host,
// node name, user cookie, or existing connection from the environment.
type sandboxNode struct {
	t               *testing.T
	name, dir, addr string
	env             []string
	stop            func(syscall.Signal)
}

func newCluster(t *testing.T) []*sandboxNode {
	t.Helper()
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, ".erlang.cookie"), []byte(rand.Text()), 0600); err != nil {
		t.Fatal(err)
	}
	// RabbitMQ resolves its own host even with loopback listeners. A sandbox
	// without DNS must not spend the AMQP handshake budget waiting on a lookup.
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	inetrc := filepath.Join(base, "inetrc")
	resolver := fmt.Sprintf("{lookup, [file]}.\n{host, {127,0,0,1}, [\"localhost\", %q]}.\n", hostname)
	if err := os.WriteFile(inetrc, []byte(resolver), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + base, "TMPDIR=" + base, "PATH=" + os.Getenv("PATH"), "ERL_INETRC=" + inetrc, "ERL_EPMD_ADDRESS=127.0.0.1", "LC_ALL=C", "LANG=C"}
	if v := os.Getenv("ERL_ROOTDIR"); v != "" {
		env = append(env, "ERL_ROOTDIR="+v)
	}
	if _, err := exec.LookPath("rabbitmqctl"); err != nil {
		t.Fatal(err)
	}
	used := make(map[int]bool)
	port := func() string {
		for {
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			n := l.Addr().(*net.TCPAddr).Port
			l.Close()
			if !used[n] {
				used[n] = true
				return strconv.Itoa(n)
			}
		}
	}
	epmd := port()
	env = append(env, "ERL_EPMD_PORT="+epmd)
	startSandbox(t, base, env, "epmd", "-address", "127.0.0.1", "-port", epmd)
	id := "runa" + strings.ToLower(rand.Text()[:8])
	var nodes []*sandboxNode
	for i := range 3 {
		name := fmt.Sprintf("%s%d@localhost", id, i)
		root := filepath.Join(base, strconv.Itoa(i))
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		addr := "127.0.0.1:" + port()
		conf := filepath.Join(root, "rabbitmq.conf")
		body := "listeners.tcp.1 = " + addr + "\ndistribution.listener.interface = 127.0.0.1\n"
		if i > 0 {
			body += "cluster_formation.peer_discovery_backend = classic_config\ncluster_formation.classic_config.nodes.1 = " + nodes[0].name + "\n"
		}
		if err := os.WriteFile(conf, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		ctlPort := port()
		const flags = " +S 2:2 +A 2 +SDcpu 1 +SDio 1 -start_epmd false -kernel inet_dist_use_interface {127,0,0,1}"
		node := &sandboxNode{t: t, name: name, dir: root, addr: addr, env: append(slices.Clone(env),
			"RABBITMQ_NODENAME="+name, "RABBITMQ_NODE_IP_ADDRESS=127.0.0.1", "RABBITMQ_DIST_PORT="+port(),
			"RABBITMQ_CTL_DIST_PORT_MIN="+ctlPort, "RABBITMQ_CTL_DIST_PORT_MAX="+ctlPort,
			"RABBITMQ_CONFIG_FILE="+conf, "RABBITMQ_CONF_ENV_FILE="+filepath.Join(root, "env"),
			"RABBITMQ_MNESIA_BASE="+filepath.Join(root, "data"), "RABBITMQ_LOG_BASE="+filepath.Join(root, "logs"),
			"RABBITMQ_ENABLED_PLUGINS_FILE="+filepath.Join(root, "plugins"),
			"RABBITMQ_PLUGINS_EXPAND_DIR="+filepath.Join(root, "expanded"), "ERL_CRASH_DUMP="+filepath.Join(root, "crash.dump"),
			"RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS="+flags, "RABBITMQ_CTL_ERL_ARGS="+flags)}
		node.launch()
		node.ready()
		nodes = append(nodes, node)
	}
	return nodes
}

func startSandbox(t *testing.T, dir string, env []string, bin string, args ...string) func(syscall.Signal) {
	t.Helper()
	log, err := os.OpenFile(filepath.Join(dir, "process.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env, cmd.Stderr, cmd.Stdout = dir, env, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	stop := func(sig syscall.Signal) {
		select {
		case <-done:
			return
		default:
		}
		_ = syscall.Kill(-cmd.Process.Pid, sig)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
	}
	t.Cleanup(func() { stop(syscall.SIGTERM) })
	return stop
}

func (n *sandboxNode) launch() {
	n.t.Helper()
	n.stop = startSandbox(n.t, n.dir, n.env, "rabbitmq-server")
}
func (n *sandboxNode) ready() {
	n.t.Helper()
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); {
		conn, err := net.DialTimeout("tcp4", n.addr, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			n.t.Logf("%s listening on loopback", n.name)
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	n.t.Fatalf("node %s did not start", n.name)
}

func (n *sandboxNode) dial() *amqp091.Connection {
	n.t.Helper()
	conn, err := amqp091.Dial("amqp://" + n.addr + "/")
	if err != nil {
		n.t.Fatal(err)
	}
	n.t.Cleanup(func() { _ = conn.CloseDeadline(time.Now().Add(3 * time.Second)) })
	return conn
}

type quorumState struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Leader   string   `json:"leader"`
	Members  []string `json:"members"`
	Online   []string `json:"online"`
	Ready    int      `json:"messages_ready"`
	InFlight int      `json:"messages_unacknowledged"`
}

func (n *sandboxNode) inspect() (quorumState, error) {
	ctx, cancel := context.WithTimeout(n.t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rabbitmqctl", "-q", "list_queues", "name", "type", "leader", "members", "online", "messages_ready", "messages_unacknowledged", "--formatter", "json")
	cmd.Env, cmd.Dir = n.env, n.dir
	cmd.WaitDelay = time.Second
	body, err := cmd.Output()
	if err != nil {
		return quorumState{}, err
	}
	var rows []quorumState
	if err = json.Unmarshal(body, &rows); err != nil {
		return quorumState{}, err
	}
	if len(rows) != 1 {
		return quorumState{}, fmt.Errorf("got %d queues", len(rows))
	}
	return rows[0], nil
}

func (n *sandboxNode) waitQuorum(online, total, inFlight int) quorumState {
	n.t.Helper()
	var state quorumState
	var err error
	for deadline := time.Now().Add(35 * time.Second); time.Now().Before(deadline); {
		state, err = n.inspect()
		matches := state.Ready+state.InFlight == total && (inFlight < 0 || state.InFlight == inFlight)
		healthy := len(state.Members) == 3 && len(state.Online) == online && slices.Contains(state.Online, state.Leader)
		if err == nil && state.Type == "quorum" && matches && healthy {
			n.t.Logf("quorum status: %+v", state)
			return state
		}
		time.Sleep(500 * time.Millisecond)
	}
	n.t.Fatalf("quorum did not converge: %+v, %v", state, err)
	return state
}

func TestQuorumFailover(t *testing.T) {
	nodes := newCluster(t)
	ctx := t.Context()
	const name = "quorum"
	pending := make(map[string]bool)
	push := func(d queue.Driver, id string) {
		t.Helper()
		got, err := d.Push(ctx, name, &queue.JobMessage{ID: id, Name: "verify", Payload: []byte("body-" + id)})
		if err != nil || got != id {
			t.Fatalf("publish %s: got %q, %v", id, got, err)
		}
		pending[id] = true
	}
	initial := Driver(nodes[0].dial(), Quorum())
	for i := range 12 {
		push(initial, fmt.Sprintf("before-%d", i))
	}
	state := nodes[0].waitQuorum(3, len(pending), 0)
	index := slices.IndexFunc(nodes, func(n *sandboxNode) bool { return n.name == state.Leader })
	if index < 0 {
		t.Fatal("unexpected leader outside the sandbox")
	}
	leader, survivor := nodes[index], nodes[(index+1)%len(nodes)]
	opts := defaultOptions()
	applyOptions(&opts, URL("amqp://"+leader.addr+"/"), Failover("amqp://"+survivor.addr+"/"), Quorum())
	conn, err := opts.dial()
	if err != nil {
		t.Fatal(err)
	}
	d := newDriver(conn, opts, true)
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	reserve := func() *queue.JobMessage {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			messages, err := d.Reserve(ctx, name, 1, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if len(messages) == 1 {
				return messages[0]
			}
		}
		t.Fatalf("missing deliveries: %v", pending)
		return nil
	}
	held := reserve()
	survivor.waitQuorum(3, len(pending), 1)
	t.Logf("killing leader %s with delivery %s unacknowledged", leader.name, held.ID)
	leader.stop(syscall.SIGKILL)
	survivor.waitQuorum(2, len(pending), -1)
	if !conn.IsClosed() {
		t.Fatal("leader connection remained open")
	}
	if err := d.Release(held.ReservationContext(ctx), name, held.ID, 0, "stale"); err == nil {
		t.Fatal("released a stale delivery")
	}
	push(d, "during-outage")
	survivor.waitQuorum(2, len(pending), -1)
	t.Log("publisher recovered on a surviving node")
	drain := func() {
		t.Helper()
		total := len(pending)
		for len(pending) > 0 {
			item := reserve()
			if !pending[item.ID] || string(item.Payload) != "body-"+item.ID || item.Attempt != 1 {
				t.Fatalf("unexpected delivery %q attempt %d", item.ID, item.Attempt)
			}
			if item.ID == held.ID {
				if item.ReservationToken == held.ReservationToken {
					t.Fatal("reused a reservation token")
				}
				if err := d.Ack(held.ReservationContext(ctx), name, held.ID); err == nil {
					t.Fatal("stale token accepted")
				}
				t.Log("redelivery received with a fresh token")
			}
			if err := d.Ack(item.ReservationContext(ctx), name, item.ID); err != nil {
				t.Fatal(err)
			}
			delete(pending, item.ID)
		}
		t.Logf("verified and acknowledged %d distinct confirmed messages", total)
	}
	// The remaining quorum can keep a disconnected consumer's delivery
	// outstanding until the failed node is known to be gone or rejoins.
	leader.launch()
	leader.ready()
	leader.waitQuorum(3, len(pending), 0)
	drain()
	survivor.waitQuorum(3, 0, 0)
	for i := range 8 {
		push(d, fmt.Sprintf("persistent-%d", i))
	}
	// A live consumer may hold one prefetched delivery during the outage.
	survivor.waitQuorum(3, len(pending), 1)
	t.Log("stopping all three brokers and restarting from the same data directories")
	for _, n := range nodes {
		n.stop(syscall.SIGKILL)
	}
	if _, err := d.Push(ctx, name, &queue.JobMessage{ID: "offline", Name: "verify"}); err == nil {
		t.Fatal("reported a confirmed publish with all nodes down")
	}
	t.Log("publish failed while all brokers were offline")
	for _, n := range nodes {
		n.launch()
	}
	for _, n := range nodes {
		n.ready()
	}
	survivor.waitQuorum(3, len(pending), 0)
	drain()
	survivor.waitQuorum(3, 0, 0)
	if err := d.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Reserve(ctx, name, 1, time.Minute); err == nil {
		t.Fatal("closed driver reconnected")
	}
}
