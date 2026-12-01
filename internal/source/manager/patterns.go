package manager

import (
	"regexp"

	"github.com/c3y1huang/longhorn-timeline/internal/event"
	"github.com/c3y1huang/longhorn-timeline/internal/resolve"
	"github.com/c3y1huang/longhorn-timeline/internal/source/logline"
)

// pattern describes one log line that the timeline shows, and how to turn
// that line into an event.
type pattern struct {
	name string

	// message is the regular expression for the log message.
	// A named group such as (?P<to>...) is saved as the event field "to".
	// The group named "object" is different: it is the name of the object.
	message *regexp.Regexp

	// objectField is the log field that has the object name, such as
	// "replica". Leave it empty when the name is in the message.
	objectField string

	eventType event.Type

	// to is the new value. Set it when the line does not say the new value.
	// For example, the line "Created volume vol-1" uses to: "created".
	to string

	// copyFields copies log fields into the event. For example,
	// {"from": "owner"} saves the log field "owner" as the event field "from".
	copyFields map[string]string
}

// volumeEvent matches the first part of a Kubernetes event about a volume.
// longhorn-manager also writes these events to its log, like this:
//
//	Event(v1.ObjectReference{Kind:"Volume", Namespace:"longhorn-system", Name:"vol-1", ...}): type: 'Normal' reason: 'Attached' ...
const volumeEvent = `^Event\(v1\.ObjectReference\{Kind:"Volume", Namespace:"[^"]*", Name:"(?P<object>[^"]+)", .*\}\): type: '\w+' `

// patterns is the list of log lines that become events.
//
// Every event has the field "to", which is the new value.
// An event also has the field "from" when the line gives the old value.
//
// # Robustness of a volume
//
// The longhorn-manager of the node that owns the volume writes a line
// when it changes the robustness:
//
//	msg="Engine of volume dead unexpectedly, setting v.Status.Robustness to faulted" volume=vol-1
//	msg="EngineFrontend of volume dead unexpectedly, setting v.Status.Robustness to faulted" volume=vol-1
//	Event(... Kind:"Volume" ... Name:"vol-1" ...): type: 'Normal' reason: 'Degraded' volume vol-1 became degraded
//	Event(... Kind:"Volume" ... Name:"vol-1" ...): type: 'Normal' reason: 'Healthy' volume vol-1 became healthy
//
// Some things to know about these lines:
//   - The event does not say why a volume is faulted. The state events of
//     the engine and of the engine frontend, a short time before, say
//     which one is dead.
//   - The manager writes a "faulted" line each time it looks at the
//     volume, so there are several in a row. The timeline shows them as
//     one event with a count.
//   - Next to each "faulted" line is a Kubernetes event with the reason
//     DetachedUnexpectedly and the same text. It is not in the list: it
//     would count every change two times.
//   - A volume can become faulted with no such line. One bundle has a
//     volume that is faulted in the YAML, and the last line of its
//     robustness in the log is "became degraded". So the last event is
//     the last change that the manager wrote, and not always the
//     robustness at the end.
//
// The four lines are tested against a real log.
var patterns = []pattern{
	{
		name:        "instance state",
		message:     regexp.MustCompile(`^Instance \S+ state is updated from (?P<from>\S*) to (?P<to>\S+)$`),
		objectField: "instance",
		eventType:   event.TypeState,
	},
	{
		name:        "volume owner",
		message:     regexp.MustCompile(`^Volume got new owner (?P<to>\S+)$`),
		objectField: "volume",
		eventType:   event.TypeOwner,
		copyFields:  map[string]string{"from": "owner"},
	},
	{
		name:        "engine owner",
		message:     regexp.MustCompile(`^Engine got new owner (?P<to>\S+)$`),
		objectField: "engine",
		eventType:   event.TypeOwner,
	},
	{
		name:        "engine frontend owner",
		message:     regexp.MustCompile(`^EngineFrontend got new owner (?P<to>\S+)$`),
		objectField: "engineFrontend",
		eventType:   event.TypeOwner,
	},
	{
		name:        "replica owner",
		message:     regexp.MustCompile(`^Replica got new owner (?P<to>\S+)$`),
		objectField: "replica",
		eventType:   event.TypeOwner,
		copyFields:  map[string]string{"from": "ownerID"},
	},
	{
		name:      "volume created",
		message:   regexp.MustCompile(`^Created volume (?P<object>\S+): `),
		eventType: event.TypeState,
		to:        "created",
	},
	{
		name:      "volume attached",
		message:   regexp.MustCompile(volumeEvent + `reason: 'Attached' volume \S+ has been attached to (?P<node>\S+)$`),
		eventType: event.TypeState,
		to:        "attached",
	},
	{
		name:      "volume detached",
		message:   regexp.MustCompile(volumeEvent + `reason: 'Detached' `),
		eventType: event.TypeState,
		to:        "detached",
	},
	{
		name:      "volume deleted",
		message:   regexp.MustCompile(`^Deleted volume (?P<object>\S+)$`),
		eventType: event.TypeState,
		to:        "deleted",
	},
	{
		name:        "volume faulted",
		message:     regexp.MustCompile(`^(?:Engine|EngineFrontend) of volume dead unexpectedly, setting v\.Status\.Robustness to faulted$`),
		objectField: "volume",
		eventType:   event.TypeRobustness,
		to:          "faulted",
	},
	{
		name:      "volume degraded",
		message:   regexp.MustCompile(volumeEvent + `reason: 'Degraded' volume \S+ became degraded$`),
		eventType: event.TypeRobustness,
		to:        "degraded",
	},
	{
		name:      "volume healthy",
		message:   regexp.MustCompile(volumeEvent + `reason: 'Healthy' volume \S+ became healthy$`),
		eventType: event.TypeRobustness,
		to:        "healthy",
	},
	{
		name:        "restore started",
		message:     regexp.MustCompile(`^Restoring backup$`),
		objectField: "engine",
		eventType:   event.TypeRestore,
		to:          "started",
		copyFields:  map[string]string{"backup": "requestedRestoredBackupName"},
	},
	{
		name:        "restore restarted",
		message:     regexp.MustCompile(`^Restarted the backup restore after an engine-level error$`),
		objectField: "engine",
		eventType:   event.TypeRestore,
		to:          "restarted",
		copyFields:  map[string]string{"backup": "backup", "error": "error"},
	},
}

// Match turns a log line into an event. It returns false when the line is
// not in patterns, or when the line is about another volume.
//
// Match does not know which file the line came from. The caller must set
// the node, file, line number, and raw text of the event.
func Match(e logline.Entry, v *resolve.Volume) (event.Event, bool) {
	for _, p := range patterns {
		groups := p.message.FindStringSubmatch(e.Message)
		if groups == nil {
			continue
		}

		name := e.Fields[p.objectField]
		fields := map[string]string{}
		for i, group := range p.message.SubexpNames() {
			switch {
			case group == "" || groups[i] == "":
				// Skip a group that has no name or that matched nothing.
			case group == "object":
				name = groups[i]
			default:
				fields[group] = groups[i]
			}
		}

		// Skip the line when the object does not belong to this volume.
		object, ok := v.Find(name)
		if !ok {
			return event.Event{}, false
		}

		if p.to != "" {
			fields["to"] = p.to
		}
		for eventField, logField := range p.copyFields {
			if value := e.Fields[logField]; value != "" {
				fields[eventField] = value
			}
		}
		return event.Event{
			Time:   e.Time,
			Source: event.SourceManager,
			Kind:   object.Kind,
			Object: object.Name,
			Type:   p.eventType,
			Fields: fields,
		}, true
	}
	return event.Event{}, false
}

// Mentions reports whether a log line has the name of the volume or of one
// of its objects. The name can be in a field or in the message.
//
// Use it to count the lines that mention the volume but do not become
// events. That count shows how much the timeline leaves out.
func Mentions(e logline.Entry, v *resolve.Volume) bool {
	for _, value := range e.Fields {
		if _, ok := v.Find(value); ok {
			return true
		}
	}
	return v.MentionedIn(e.Message)
}
