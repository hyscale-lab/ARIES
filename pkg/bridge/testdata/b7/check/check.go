package check

import (
	_ "embed"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

//go:embed upstream.pb
var upstream []byte

const SlowBytes = 4 << 20

// The two commands of the exact-stream check: the input of the first, the
// stderr of each, and the exit code of each.
const (
	Managed    = "managed"
	StderrText = "stderr"
	DiagText   = "diagnostic\n"
	PeerExit   = 7
	PipeExit   = 23
)

// The fixture files, as Seed makes them. data has the hard link alias and the
// mode 0640. t4a has the hard link t4b.
const (
	Data       = "abcdef"
	Alias      = "alias"
	SourceA    = "A"
	SourceB    = "BC"
	Directory  = "dir"
	Tree       = "tree"
	LinkA      = "t4a"
	LinkB      = "t4b"
	Launched   = "launched"
	Moved      = "moved"
	DataMode   = "640"
	dataMode   = 0o640
	Depth      = 2
	rangeStart = 2
	rangeSize  = 3
	// rangePart is the part of data that the range read of T1 returns.
	rangePart = "cde"
)

// The three classes of a call. Each case is in exactly one of them.
const (
	// Compared: the call executes, and the fixture compares a result. It
	// compares the status and the audit record always. It also compares the
	// message, parts of the reply (Fields) or a side effect (Side).
	Compared = "executes with a compared result"
	// Request: the handler refuses the request before the sandbox. Nothing
	// runs there. There is no reply and no side effect, and the record of the
	// call is rejected.
	Request = "refused before the sandbox: a request error"
	// Unsupported: the call gives UNSUPPORTED with its ErrorInfo. Nothing runs.
	Unsupported = "UNSUPPORTED"
	// Empty: the call executes and its reply is empty. The fixture compares
	// the status, the record and the empty reply. A call that always gives an
	// empty reply passes. Content says where the reply with content is compared.
	Empty = "executes with an empty reply compared"
)

// The values of Fields that are not the text of a value.
const (
	// present: a message field that is set, or a scalar that is not the zero value.
	present = "present"
	// absent: the field is not set, or the list is empty.
	absent = "absent"
	// pid: the number of a process, above zero.
	pid = "pid"
)

// Root is the directory of the fixture files in the guest. Home is the home
// of the grant. The offline harness points Root at a host directory and Home
// at a directory below it, before it builds the cases.
var (
	Root = "/work"
	Home = "/root"
)

// NoHelper is true after a confirmed release: no process of the helper stays,
// after the child that waits for input has read the end of its input.
const NoHelper = `timeout 15 sh -c 'while readlink /proc/[0-9]*/exe 2>/dev/null | grep -q aries-guest; do sleep .1; done'
test "$(readlink /proc/[0-9]*/exe 2>/dev/null | grep -c aries-guest)" = 0`

const WaitForRemoval = `while :; do set -- .aries-tmp-*; test -e "$1" || break; sleep .05; done`
const Durable = `set -- .aries-tmp-*
test ! -e "$1"
for name in data alias; do
  test -f "$name"
  test ! -L "$name"
  test "$(stat -c '%i %a %s' "$name")" = "$(cat original-inode) 640 6"
  test "$(cat "$name")" = abcdef
done`

// Seed creates the fixture files in Root: data with a hard link, two sources,
// an empty directory, and a second file with a hard link for the fourth write.
const Seed = `printf ` + Data + ` >data; ln data alias; chmod 0640 data; printf ` + SourceA + ` >c1; printf ` + SourceB + ` >c2; mkdir dir; printf Q >t4a; ln t4a t4b`

// The After scripts run in Root after a grant is released. Each one exits 0
// when the files have exactly the state that the executed cases leave.
const (
	AfterAPI = `test "$(cat data)" = abcdef
test "$(stat -c %a data)" = 640
test ! -e alias
test ! -e c1
test ! -e c2
test ! -e moved
test "$(cat t4a)" = XYZ
test "$(cat t4b)" = Q
test "$(stat -c %i t4a)" != "$(stat -c %i t4b)"
test -f launched
test -d tree
test -d dir
set -- .aries-transfer-*
test ! -e "$1"`
	AfterGuest = `test "$(cat data)" = XYZ
test "$(cat new)" = BCA
test "$(cat hi)" = hi
test "$(cat sub/f)" = x
test "$(cat joined)" = abcdef
test "$(cat t4a)" = XYZ
test "$(cat t4b)" = Q
timeout 15 sh -c 'until test -e reader.done; do sleep .05; done'
test ! -e alias
test ! -e c1
test ! -e c2
set -- .aries-transfer-*
test ! -e "$1"`
)

// Case is one call to the grant listener and the result that the candidate gives.
type Case struct {
	ID, Step, Operation, Route, Mode string
	// Refusal is a concurrent mode of an UNSUPPORTED status, such as
	// guest-placement. Mode alone is then the mode of the operation.
	Refusal string
	// Want is the status of the call. Text, when set, is its exact message.
	Want codes.Code
	Text string
	// Before marks a request error that the handler gives before it marks
	// its record as failed. The record of that call stays rejected.
	Before bool
	// Open marks a stream that stays open after its first event. The probe
	// cancels the call after that event, so the result is CANCELED.
	Open bool
	// Class is one of the three classes of a call.
	Class string
	// Fields are the parts of the reply that the probe compares, for a call
	// of the class Compared. See Compare.
	Fields map[string]string
	// Side names a side effect of the call, and where the fixture proves it.
	Side string
	// Content names the call or the phase that compares the reply with
	// content, for a call of the class Empty.
	Content string
	// Keep are the parts of the reply that the probe keeps for a later case:
	// the path of the part, and the name of the value. "@name" in Fields is
	// that value.
	Keep   map[string]string
	Method protoreflect.MethodDescriptor
	frames []string
}

// Messages builds the request frames. A value in values replaces @name.
func (x Case) Messages(values map[string]string) []proto.Message {
	var msgs []proto.Message
	for _, frame := range x.frames {
		for name, value := range values {
			frame = strings.ReplaceAll(frame, "@"+name, value)
		}
		m := dynamicpb.NewMessage(x.Method.Input())
		if err := protojson.Unmarshal([]byte(frame), m); err != nil {
			panic(err)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

// Refused reports an UNSUPPORTED status with the ErrorInfo detail of the case.
func (x Case) Refused(err error) bool {
	s := status.Convert(err)
	if s.Code() != codes.Unimplemented || len(s.Details()) != 1 {
		return false
	}
	d, ok := s.Details()[0].(*errdetails.ErrorInfo)
	if !ok || d.Domain != "aries.sandbox.v1" || d.Reason != "UNSUPPORTED" {
		return false
	}
	mode := x.Mode
	if x.Refusal != "" {
		mode = x.Mode
		if mode != "" {
			mode += ","
		}
		mode += x.Refusal
	}
	for key, value := range map[string]string{"operation": x.Operation, "backend": "kubernetes"} {
		if d.Metadata[key] != value || !strings.Contains(s.Message(), value) {
			return false
		}
	}
	if d.Metadata["mode"] != mode || mode != "" && !strings.Contains(s.Message(), "in mode "+mode) {
		return false
	}
	return true
}

// Result compares the status of a call, and the parts of its reply, with the
// expectation of the case. replies are the messages that the call gave.
// values are the parts that earlier cases kept.
func (x Case) Result(err error, replies []protoreflect.Message, values map[string]string) error {
	s := status.Convert(err)
	if s.Code() != x.Want {
		return fmt.Errorf("%s: want %s, got %v", x.ID, x.Want, err)
	}
	switch {
	case x.Want == codes.Unimplemented && x.Refusal != "" && !x.Refused(err):
		return fmt.Errorf("%s: missing or wrong ErrorInfo: %v", x.ID, err)
	case x.Want == codes.Unimplemented && x.Refusal == "" && len(s.Details()) != 0:
		return fmt.Errorf("%s: plain refusal carries a detail: %v", x.ID, err)
	case x.Text != "" && s.Message() != x.Text:
		return fmt.Errorf("%s: want message %q, got %q", x.ID, x.Text, s.Message())
	}
	fields := make(map[string]string, len(x.Fields))
	for path, want := range x.Fields {
		for name, value := range values {
			want = strings.ReplaceAll(want, "@"+name, value)
		}
		fields[path] = want
	}
	if err := Compare(replies, fields); err != nil {
		return fmt.Errorf("%s: %w", x.ID, err)
	}
	return nil
}

// Kept gives the values that a case keeps from its replies.
func (x Case) Kept(replies []protoreflect.Message) map[string]string {
	values := map[string]string{}
	for path, name := range x.Keep {
		for _, m := range replies {
			if value, _, ok := valueAt(m, path); ok {
				values[name] = value
				break
			}
		}
	}
	return values
}

// Compare reports the first difference between the replies and the fields
// that a case names. A path is the fields that the reply holds, with a dot
// between them; a number is the index in a list. The value of a path is the
// text of the scalar. A path that many replies hold is compared as one
// value: bytes are joined with nothing, the rest with a comma. Three values
// are special: present, absent and pid.
func Compare(replies []protoreflect.Message, fields map[string]string) error {
	paths := make([]string, 0, len(fields))
	for path := range fields {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		want := fields[path]
		var values []string
		kind := protoreflect.Kind(0)
		for _, m := range replies {
			if value, k, ok := valueAt(m, path); ok {
				values = append(values, value)
				kind = k
			}
		}
		got := strings.Join(values, ",")
		if kind == protoreflect.BytesKind {
			got = strings.Join(values, "")
		}
		switch want {
		case absent:
			if len(values) != 0 {
				return fmt.Errorf("%s: want it absent, got %q", path, got)
			}
		case present:
			// A message field is present when it is set. A scalar is present
			// when its text is not empty.
			empty := len(values) == 0 || len(values) == 1 && values[0] == "" && kind != protoreflect.MessageKind
			if empty {
				return fmt.Errorf("%s: want it present", path)
			}
		case pid:
			if n, err := strconv.Atoi(got); err != nil || n <= 0 {
				return fmt.Errorf("%s: want a process number, got %q", path, got)
			}
		default:
			if got != want {
				return fmt.Errorf("%s: want %q, got %q", path, want, got)
			}
		}
	}
	return nil
}

// valueAt gives the text and the kind of the field at path, when the reply
// holds it. A set message field gives an empty text.
func valueAt(m protoreflect.Message, path string) (string, protoreflect.Kind, bool) {
	parts := strings.Split(path, ".")
	for {
		// A part of a path is the name of the field in the schema, or its
		// JSON name: exit_code or exitCode.
		field := m.Descriptor().Fields().ByTextName(parts[0])
		if field == nil {
			field = m.Descriptor().Fields().ByJSONName(parts[0])
		}
		if field == nil {
			return "", 0, false
		}
		// A scalar at the end of the path is always there: a value that is not
		// set has the zero value, which is a value to compare. A message, a
		// list, or a field on the way must be set.
		scalar := len(parts) == 1 && !field.IsList() && field.Kind() != protoreflect.MessageKind
		if !scalar && !m.Has(field) {
			return "", field.Kind(), false
		}
		value := m.Get(field)
		parts = parts[1:]
		if field.IsList() {
			// A list at the end of the path gives its length. An index must be in the list.
			if len(parts) == 0 {
				return strconv.Itoa(value.List().Len()), field.Kind(), true
			}
			index, err := strconv.Atoi(parts[0])
			if err != nil || index < 0 || index >= value.List().Len() {
				return "", field.Kind(), false
			}
			value, parts = value.List().Get(index), parts[1:]
		}
		if len(parts) == 0 {
			if field.Kind() == protoreflect.MessageKind {
				return "", field.Kind(), true
			}
			return text(value, field), field.Kind(), true
		}
		if field.Kind() != protoreflect.MessageKind || !value.Message().IsValid() {
			return "", field.Kind(), false
		}
		m = value.Message()
	}
}

// text is the text of a scalar value, as the table of the cases shows it.
// An enum gives the name of its value.
func text(value protoreflect.Value, field protoreflect.FieldDescriptor) string {
	switch field.Kind() {
	case protoreflect.StringKind:
		return value.String()
	case protoreflect.BytesKind:
		return string(value.Bytes())
	case protoreflect.BoolKind:
		return strconv.FormatBool(value.Bool())
	case protoreflect.EnumKind:
		if name := field.Enum().Values().ByNumber(value.Enum()); name != nil {
			return string(name.Name())
		}
		return strconv.FormatUint(uint64(value.Enum()), 10)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Int64Kind, protoreflect.Sint64Kind:
		return strconv.FormatInt(value.Int(), 10)
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind:
		return strconv.FormatUint(value.Uint(), 10)
	}
	panic("a kind without a text: " + field.Kind().String())
}

// Proof says what the fixture compares for a case of the class Compared.
func (x Case) Proof() string {
	parts := []string{"status"}
	if x.Text != "" {
		parts = append(parts, "message")
	}
	paths := make([]string, 0, len(x.Fields))
	for path := range x.Fields {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		parts = append(parts, path+" = "+x.Fields[path])
	}
	if x.Operation == "Start" && x.Want == codes.OK {
		parts = append(parts, "exit record: code 0")
	}
	parts = append(parts, "record "+x.Record())
	if x.Side != "" {
		parts = append(parts, "side effect: "+x.Side)
	}
	if x.Class == Empty {
		parts = append(parts, "an empty reply: a call that always gives an empty reply passes. The reply with content: "+x.Content)
	}
	return strings.Join(parts, "; ")
}

// Record is the audit status of the call: completed, canceled, rejected for a
// refusal before the sandbox, and failed for a failure that the sandbox gave.
// A refusal that a transfer handler reports keeps the failed mark of that handler.
func (x Case) Record() string {
	switch {
	case x.Want == codes.OK:
		return "completed"
	case x.Want == codes.Canceled:
		return "canceled"
	case x.Want == codes.PermissionDenied || x.Before:
		return "rejected"
	case x.Want == codes.Unimplemented:
		// A refusal of a transfer handler comes after its failed mark: a
		// virtual file, and a relative path in WriteFiles or Compose.
		if x.Refusal == "virtual-file" || x.Refusal == "metadata" || x.Refusal == "relative-home" && (x.Operation == "WriteFiles" || x.Operation == "Compose") {
			return "failed"
		}
		return "rejected"
	}
	// These handlers mark their record as failed before they reach the sandbox.
	for _, op := range []string{"Stat", "MakeDir", "Move", "ListDir", "Remove", "WatchDir", "CreateWatcher", "ReadFile", "WriteFiles", "Compose"} {
		if x.Operation == op {
			return "failed"
		}
	}
	return "rejected"
}

// ExecUser is the execution user of the grant of a phase. The root phases
// keep the empty user, so the pod runs as the image user.
func ExecUser(phase string) string {
	switch phase {
	case "nonroot":
		return "33:33"
	case "relative", "setpriv":
		return "1000:1000"
	}
	return ""
}

// User is the Basic user that selects the identity of the grant of a phase.
func User(phase string) string {
	if phase == "routes" {
		return "daemon:"
	}
	uid, _, _ := strings.Cut(ExecUser(phase), ":")
	if uid == "" {
		return "root:"
	}
	return uid + ":"
}

func Cases(group string) []Case {
	var descriptors descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(upstream, &descriptors); err != nil {
		panic(err)
	}
	files, err := protodesc.NewFiles(&descriptors)
	if err != nil {
		panic(err)
	}
	methods := map[string]protoreflect.MethodDescriptor{}
	var cases []Case
	add := func(step, op, mode string, want codes.Code, text string, frames ...string) *Case {
		m := methods[op]
		cases = append(cases, Case{ID: fmt.Sprintf("%s-%s-%d", group, op, len(cases)), Step: step, Operation: op, Route: "/" + string(m.Parent().FullName()) + "/" + op, Mode: mode, Want: want, Text: text, Method: m, frames: frames})
		return &cases[len(cases)-1]
	}
	// runs is a call of the class Compared, with the parts of its reply and
	// its side effect. refuses is a call of the class Request. refuse is a
	// call of the class Unsupported, with the concurrent mode of its detail.
	runs := func(step, op, mode string, want codes.Code, text string, fields map[string]string, side string, frames ...string) *Case {
		c := add(step, op, mode, want, text, frames...)
		c.Class, c.Fields, c.Side = Compared, fields, side
		return c
	}
	refuses := func(step, op, mode string, want codes.Code, text string, frames ...string) *Case {
		c := add(step, op, mode, want, text, frames...)
		c.Class = Request
		return c
	}
	// empties is a call of the class Empty: its reply is empty, and content
	// names where the reply with content is compared.
	empties := func(step, op, mode, content string, fields map[string]string, frames ...string) {
		c := add(step, op, mode, codes.OK, "", frames...)
		c.Class, c.Fields, c.Content = Empty, fields, content
	}
	refuse := func(step, op, mode, refusal string, frames ...string) {
		c := add(step, op, mode, codes.Unimplemented, "", frames...)
		c.Refusal, c.Class = refusal, Unsupported
	}
	join := func(name string) string { return Root + "/" + name }
	plain := func(name string) string { return `{"path":"` + name + `"}` }
	const launch = `{"process":{"cmd":"/usr/bin/touch","args":["%s"]}`
	// dataEntry is the entry of the file data as Seed makes it.
	dataEntry := map[string]string{"entry.name": "data", "entry.path": join("data"), "entry.type": "FILE_TYPE_FILE", "entry.size": strconv.Itoa(len(Data)), "entry.mode": strconv.Itoa(dataMode)}
	// started is the stream of a process that exits with zero: the start
	// event with its process number, then the end event.
	started := func() map[string]string {
		return map[string]string{"event.start.pid": pid, "event.end.exitCode": "0", "event.end.exited": "true"}
	}
	for _, name := range []protoreflect.FullName{"process.Process", "filesystem.Filesystem", "aries.sandbox.v1.FileTransfer"} {
		svc := transfer.File_transfer_transfer_proto.Services().Get(0)
		if name != svc.FullName() {
			d, err := files.FindDescriptorByName(name)
			if err != nil {
				panic(err)
			}
			svc = d.(protoreflect.ServiceDescriptor)
		}
		for i := range svc.Methods().Len() {
			m := svc.Methods().Get(i)
			op := string(m.Name())
			methods[op] = m
			if group == "routes" {
				add("admission", op, "", codes.PermissionDenied, "", "{}").Class = Request
			}
		}
	}
	if group == "routes" {
		return cases
	}
	ok, lost, no, bad, pre := codes.OK, codes.Canceled, codes.NotFound, codes.InvalidArgument, codes.FailedPrecondition
	const (
		header = `{"header":{"path":"%s","size":3}}`
		chunk  = `{"chunk":"WFla"}`
		end    = `{"end":{}}`
		// written is the content of the chunk: base64 WFla.
		written = "XYZ"
	)
	switch group {
	case "api":
		fileLaunched := "the file " + Launched + " exists at the end (AfterAPI)"
		runs("P1", "Start", "pipes", ok, "", started(), fileLaunched, fmt.Sprintf(launch+`,"tag":"pipe"}`, join(Launched)))
		// The process of P1 has ended, so the list has no process.
		empties("P1", "List", "", "api-List-44", map[string]string{"processes": absent}, "{}")
		// Connect gets the retained exit of the process of P1.
		runs("P2", "Connect", "", ok, "", started(), "", `{"process":{"tag":"pipe"}}`)
		refuses("P2", "Update", "noop", no, "process not found", `{"process":{"tag":"pipe"}}`)
		refuses("P3", "SendInput", "pipes", codes.Unimplemented, "missing process selector", `{"input":{"stdin":"b25lCg=="}}`)
		refuses("P3", "StreamInput", "", no, "process not found", `{"start":{"process":{"tag":"pipe"}}}`, `{"data":{"input":{"stdin":"dHdvCg=="}}}`)
		refuses("P4", "CloseStdin", "", no, "process not found", `{"process":{"tag":"pipe"}}`)
		refuses("P5", "Connect", "", no, "process not found", `{"process":{"tag":"missing"}}`)
		refuses("P5", "SendInput", "", codes.Unimplemented, "missing process selector", "{}")
		runs("P6", "Start", "pty", ok, "", started(), fileLaunched, fmt.Sprintf(launch+`,"pty":{"size":{"cols":80,"rows":24}}}`, join(Launched)))
		refuses("P6", "SendInput", "pty", codes.Unimplemented, "missing process selector", `{"input":{"pty":"cGluZwo="}}`)
		refuses("P6", "Update", "pty", codes.Unimplemented, "missing process selector", `{"pty":{"size":{"cols":100,"rows":40}}}`)
		for _, sig := range []string{"SIGNAL_UNSPECIFIED", "SIGNAL_SIGKILL", "SIGNAL_SIGTERM"} {
			refuses("P7", "SendSignal", "", codes.Unimplemented, "missing process selector", `{"signal":"`+sig+`"}`)
		}
		runs("P8", "Start", "pipes", ok, "", started(), fileLaunched, fmt.Sprintf(launch+`,"stdin":false}`, join(Launched)))
		refuses("P8", "StreamInput", "", codes.Unimplemented, "missing input event", "{}")
		runs("F1", "MakeDir", "", ok, "", map[string]string{"entry.path": join(Tree + "/deep"), "entry.type": "FILE_TYPE_DIRECTORY"}, Tree+" is a directory at the end (AfterAPI)", plain(join(Tree+"/deep")))
		runs("F2", "Stat", "", ok, "", dataEntry, "", plain(join("data")))
		// F3 lists the files of Root and the children of its directories, in
		// the order of the reply.
		entries, listing := map[string]string{}, []string{Alias, "c1", "c2", "data", Directory, Launched, LinkA, LinkB, Tree, Tree + "/deep"}
		for i, name := range listing {
			entries[fmt.Sprintf("entries.%d.path", i)] = join(name)
		}
		for _, name := range []string{Directory, Tree, Tree + "/deep"} {
			entries[fmt.Sprintf("entries.%d.type", slices.Index(listing, name))] = "FILE_TYPE_DIRECTORY"
		}
		runs("F3", "ListDir", "", ok, "", entries, "", `{"path":"`+Root+`","depth":`+strconv.Itoa(Depth)+`}`)
		runs("F4", "Move", "", ok, "", map[string]string{"entry.path": join(Moved), "entry.type": "FILE_TYPE_DIRECTORY"}, "the entry is at "+Moved+": F4 Remove acts on it", `{"source":"`+join(Tree+"/deep")+`","destination":"`+join(Moved)+`"}`)
		runs("F4", "Remove", "", ok, "", nil, "the entry "+Moved+" is absent (AfterAPI)", plain(join(Moved)))
		// The message has the path that the helper tried: the relative path is
		// in the home of the grant.
		runs("F5", "Stat", "", no, "", nil, "", `{"path":"identity-marker"}`).Text = "lstat " + Home + "/identity-marker: no such file or directory"
		// A watch stream opens with its start event, an empty message.
		stream := map[string]string{"start": present}
		// Each stream is open after its start event. The probe ends it there.
		runs("W1-W2", "WatchDir", "", lost, "", stream, "", plain(Root))
		runs("W3-W4", "WatchDir", "recursive", lost, "", stream, "", `{"path":"`+Root+`","recursive":true}`)
		runs("W3-W4", "WatchDir", "recursive", no, "", nil, "", `{"path":"relative","recursive":true}`).Text = "stat " + Home + "/relative: no such file or directory"
		id, keep := map[string]string{"watcher_id": present}, map[string]string{"watcher_id": "watcher"}
		// The next four calls use the ID of this watcher.
		runs("W1-W2", "CreateWatcher", "", ok, "", id, "", plain(Root)).Keep = keep
		// This watcher has no client stream. It stays until the release, which must dispose it.
		runs("W3-W4", "CreateWatcher", "recursive", ok, "", id, "the watcher is still there at the release, which must dispose it", `{"path":"`+Root+`","recursive":true}`).Keep = keep
		// No change came after the watcher was made.
		empties("W2-W4", "GetWatcherEvents", "", "the phase guest (events-0 and nested-events-0)", map[string]string{"events": absent}, `{"watcher_id":"@watcher"}`)
		runs("W2-W4", "RemoveWatcher", "", ok, "", nil, "the ID is not valid after this: the next two calls refuse it", `{"watcher_id":"@watcher"}`)
		refuses("W2-W4", "GetWatcherEvents", "", no, "watcher not found", `{"watcher_id":"@watcher"}`)
		refuses("W2-W4", "RemoveWatcher", "", no, "watcher not found", `{"watcher_id":"@watcher"}`)
		runs("T1", "ReadFile", "", ok, "", map[string]string{"header.size": strconv.Itoa(len(Data)), "chunk": Data}, "", plain(join("data")))
		refuse("T1", "ReadFile", "", "virtual-file", plain("/proc/version"))
		runs("T1", "ReadFile", "range", ok, "", map[string]string{"header.size": strconv.Itoa(len(Data)), "chunk": rangePart}, "", `{"path":"`+join("data")+`","offset":`+strconv.Itoa(rangeStart)+`,"length":`+strconv.Itoa(rangeSize)+`}`)
		runs("T1-T2", "WriteFiles", "", ok, "", map[string]string{"entries.0.path": join("data"), "entries.0.size": strconv.Itoa(len(written)), "entries.0.mode": strconv.Itoa(dataMode)}, "the bytes of data after this call: guest reads them back after the same call", fmt.Sprintf(header, join("data")), chunk, end)
		runs("T3", "WriteFiles", "", bad, "invalid file boundaries or size", nil, "data keeps its bytes: guest reads them back after the same call", fmt.Sprintf(header, join("data")), `{"chunk":"WFk="}`)
		runs("T4", "WriteFiles", "", bad, "destination alias", nil, LinkA+" has XYZ and "+LinkB+" keeps Q with another inode (AfterAPI)", fmt.Sprintf(header, join(LinkA)), chunk, end, fmt.Sprintf(header, join(LinkB)), chunk, end)
		runs("T5", "Compose", "", ok, "", map[string]string{"entry.path": join("data"), "entry.size": strconv.Itoa(len(SourceA) + len(SourceB)), "entry.mode": strconv.Itoa(dataMode)}, "c1 and c2 are absent (AfterAPI)", `{"source_paths":["`+join("c2")+`","`+join("c1")+`"],"destination":"`+join("data")+`"}`)
		// The message has the first source that is absent: T5 removed c1.
		runs("T6", "Compose", "", no, "", nil, "", `{"source_paths":["`+join("c1")+`","`+join("missing")+`"],"destination":"`+join("data")+`"}`).Text = "lstat " + join("c1") + ": no such file or directory"
		runs("T6", "Compose", "", ok, "", map[string]string{"entry.path": join("data"), "entry.size": strconv.Itoa(len(Data)), "entry.mode": strconv.Itoa(dataMode)}, Alias+" is absent and data has its old bytes (AfterAPI)", `{"source_paths":["`+join(Alias)+`"],"destination":"`+join("data")+`"}`)
		runs("T6", "Compose", "", pre, "expected a regular file", nil, "", `{"source_paths":["`+join(Directory)+`"],"destination":"`+join("data")+`"}`)
		refuses("T6", "Compose", "", bad, "expected sources and destination", `{"source_paths":[],"destination":"`+join("data")+`"}`).Before = true
		// A List with content comes last: it needs a process that is alive,
		// and that process lives until the release. The probe keeps the
		// process number of the Start for the List.
		live := runs("P9", "Start", "pipes", lost, "", map[string]string{"event.start.pid": pid}, "the process is in the list of the next call", `{"process":{"cmd":"/bin/cat"},"tag":"live"}`)
		live.Open, live.Keep = true, map[string]string{"event.start.pid": "pid"}
		runs("P9", "List", "", ok, "", map[string]string{"processes": "1", "processes.0.pid": "@pid", "processes.0.tag": "live", "processes.0.config.cmd": "/bin/cat"}, "", "{}")
		for i := range cases {
			// A watch stream stays open after its start event.
			if cases[i].Operation == "WatchDir" && cases[i].Want == lost {
				cases[i].Open = true
			}
		}
	case "refused", "nonroot":
		// Each procedure that starts the helper refuses before any event.
		for _, row := range []struct{ op, mode, frame string }{
			{"Start", "pipes", fmt.Sprintf(launch+`}`, join(Launched))},
			{"Start", "pty", fmt.Sprintf(launch+`,"pty":{}}`, join(Launched))},
			{"Stat", "", plain(join("data"))},
			{"WatchDir", "", plain(Root)},
			{"WatchDir", "recursive", `{"path":"` + Root + `","recursive":true}`},
			{"CreateWatcher", "", plain(Root)},
			{"ReadFile", "", plain(join("data"))},
			{"ReadFile", "range", `{"path":"` + join("data") + `","length":0}`},
			{"WriteFiles", "", fmt.Sprintf(header, join("data")) + "\n" + chunk + "\n" + end},
			{"Compose", "", `{"source_paths":["` + join("c2") + `"],"destination":"` + join("data") + `"}`},
		} {
			refuse("G", row.op, row.mode, "guest-placement", strings.Split(row.frame, "\n")...)
		}
	case "place":
		runs("G", "Stat", "", ok, "", dataEntry, "", plain(join("data")))
	case "relative":
		// The execution user has no account entry, so a relative path has no home.
		refuse("H", "Stat", "", "relative-home", `{"path":"identity-marker"}`)
	case "setpriv":
		runs("H", "Stat", "", ok, "", dataEntry, "", plain(join("data")))
	}
	return cases
}

// Table is the list of the cases of a group, as a Markdown table: the class
// of each call, its status, what the fixture compares, and its message.
func Table(group string) string {
	var b strings.Builder
	b.WriteString("| Step | ID | Call | Mode | Class | Status | What the fixture compares | Message |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, x := range Cases(group) {
		call := strings.TrimPrefix(x.Route, "/")
		call = strings.Replace(call, "process.Process/", "Process.", 1)
		call = strings.Replace(call, "filesystem.Filesystem/", "Filesystem.", 1)
		call = strings.Replace(call, "aries.sandbox.v1.FileTransfer/", "FileTransfer.", 1)
		mode, compared, message := x.Mode, "status; message; record "+x.Record(), x.Text
		if mode == "" {
			mode = "-"
		}
		if x.Class == Compared || x.Class == Empty {
			compared = x.Proof()
		}
		if message == "" {
			switch {
			case x.Class == Unsupported:
				message = "backend kubernetes does not support " + x.Operation
				want := x.Mode
				if x.Refusal != "" {
					want = withMode(x.Mode, x.Refusal)
				}
				if want != "" {
					message += " in mode " + want
				}
			case x.Want == codes.NotFound:
				message = "the message names the path that is absent"
			case x.Want == codes.Canceled:
				message = "context canceled"
			default:
				message = "-"
			}
		}
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s | %s | `%s` | %s | %s |\n", x.Step, x.ID, call, mode, x.Class, x.Want, compared, message)
	}
	return b.String()
}

// withMode puts a concurrent mode after the mode of the operation.
func withMode(mode, concurrent string) string {
	if mode != "" {
		return mode + "," + concurrent
	}
	return concurrent
}
