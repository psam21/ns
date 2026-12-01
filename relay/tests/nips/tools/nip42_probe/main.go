package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/coder/websocket"
	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip42"
)

const probeTimeout = 45 * time.Second

func main() {
	relayURL := flag.String("relay", "wss://relay.epochshield.com", "relay WebSocket URL")
	authRelayURL := flag.String("auth-relay", "wss://relay.epochshield.com", "relay URL included in the AUTH event")
	queryID := flag.String("query-id", "", "optional event ID to retrieve after authentication")
	publish := flag.Bool("publish", false, "read one signed event from stdin and publish it after authentication")
	// NIP-67: assert an unauthenticated subscription that can match withheld
	// events is told so, and that the hint disappears after AUTH.
	checkEOSEHints := flag.Bool("check-eose-hints", false, "verify the NIP-67 auth hint before and after authenticating")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()

	secretKey := os.Getenv("NIP_TEST_SECRET_KEY")
	if secretKey == "" {
		secretKey = nostr.GeneratePrivateKey()
	}
	pubkey, err := nostr.GetPublicKey(secretKey)
	if err != nil {
		fail("derive probe public key", err)
	}

	if *checkEOSEHints {
		if err := checkEOSEAuthHint(ctx, *relayURL, *authRelayURL, secretKey, pubkey); err != nil {
			fail("NIP-67 auth hint", err)
		}
		return
	}

	var eventJSON []byte
	if *publish {
		eventJSON, err = io.ReadAll(io.LimitReader(os.Stdin, 2<<20))
		if err != nil {
			fail("read event from stdin", err)
		}
		if len(eventJSON) == 0 {
			fail("read event from stdin", fmt.Errorf("empty event input"))
		}
	}

	conn, _, err := websocket.Dial(ctx, *relayURL, nil)
	if err != nil {
		fail("dial relay", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "NIP-42 probe complete")

	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			fail("read relay challenge", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		challenge, ok := authChallenge(data)
		if !ok {
			continue
		}

		authEvent := nip42.CreateUnsignedAuthEvent(challenge, pubkey, *authRelayURL)
		if err := authEvent.Sign(secretKey); err != nil {
			fail("sign AUTH event", err)
		}
		message, err := json.Marshal([]interface{}{"AUTH", authEvent})
		if err != nil {
			fail("encode AUTH event", err)
		}
		if err := conn.Write(ctx, websocket.MessageText, message); err != nil {
			fail("send AUTH event", err)
		}

		for {
			messageType, response, err := conn.Read(ctx)
			if err != nil {
				fail("read AUTH acknowledgement", err)
			}
			if messageType != websocket.MessageText {
				continue
			}
			accepted, reason, matches := authAcknowledgement(response, authEvent.ID)
			if !matches {
				continue
			}
			if !accepted {
				fail("AUTH rejected", fmt.Errorf("%s", reason))
			}

			switch {
			case *publish:
				if err := publishEvent(ctx, conn, eventJSON); err != nil {
					fail("authenticated event publish", err)
				}
				return
			case *queryID != "":
				if err := queryEvent(ctx, conn, *queryID); err != nil {
					fail("authenticated event query", err)
				}
				return
			default:
				fmt.Printf("NIP-42 AUTH accepted for probe pubkey %s\n", pubkey)
				return
			}
		}
	}
}

func publishEvent(ctx context.Context, conn *websocket.Conn, eventJSON []byte) error {
	var event nostr.Event
	if err := json.Unmarshal(eventJSON, &event); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}
	if event.ID == "" {
		return fmt.Errorf("event has no id")
	}

	message, err := json.Marshal([]interface{}{"EVENT", event})
	if err != nil {
		return fmt.Errorf("encode EVENT: %w", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, message); err != nil {
		return fmt.Errorf("send EVENT: %w", err)
	}

	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("read EVENT acknowledgement: %w", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		accepted, reason, matches := eventAcknowledgement(data, event.ID)
		if !matches {
			continue
		}
		if !accepted {
			return fmt.Errorf("relay rejected event %s: %s", event.ID, reason)
		}
		fmt.Printf("NIP-42 authenticated publish accepted for event %s\n", event.ID)
		return nil
	}
}

func queryEvent(ctx context.Context, conn *websocket.Conn, eventID string) error {
	subscriptionID := fmt.Sprintf("nip-query-%d", time.Now().UnixNano())
	request, err := json.Marshal([]interface{}{"REQ", subscriptionID, map[string]interface{}{"ids": []string{eventID}, "limit": 1}})
	if err != nil {
		return fmt.Errorf("encode REQ: %w", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, request); err != nil {
		return fmt.Errorf("send REQ: %w", err)
	}
	defer func() {
		closeMessage, _ := json.Marshal([]interface{}{"CLOSE", subscriptionID})
		_ = conn.Write(ctx, websocket.MessageText, closeMessage)
	}()

	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("read event response: %w", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		event, done, err := parseQueryResponse(data, eventID)
		if err != nil {
			return err
		}
		if !done || event == nil {
			continue
		}
		encoded, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("encode event: %w", err)
		}
		fmt.Println(string(encoded))
		return nil
	}
}

func parseQueryResponse(data []byte, eventID string) (*nostr.Event, bool, error) {
	command, ok := frameCommand(data)
	if !ok {
		return nil, false, nil
	}
	switch command {
	case "EVENT":
		var frame []json.RawMessage
		if err := json.Unmarshal(data, &frame); err != nil || len(frame) < 3 {
			return nil, false, nil
		}
		var event nostr.Event
		if err := json.Unmarshal(frame[2], &event); err != nil || event.ID != eventID {
			return nil, false, nil
		}
		return &event, true, nil
	case "EOSE":
		return nil, true, fmt.Errorf("event %s not found", eventID)
	case "CLOSED", "NOTICE":
		return nil, true, fmt.Errorf("relay rejected event query: %s", string(data))
	default:
		return nil, false, nil
	}
}

func frameCommand(data []byte) (string, bool) {
	var frame []json.RawMessage
	if err := json.Unmarshal(data, &frame); err != nil || len(frame) == 0 {
		return "", false
	}
	var command string
	if err := json.Unmarshal(frame[0], &command); err != nil {
		return "", false
	}
	return command, true
}

func authChallenge(data []byte) (string, bool) {
	var frame []json.RawMessage
	if err := json.Unmarshal(data, &frame); err != nil || len(frame) != 2 {
		return "", false
	}
	var command, challenge string
	if json.Unmarshal(frame[0], &command) != nil || command != "AUTH" || json.Unmarshal(frame[1], &challenge) != nil || challenge == "" {
		return "", false
	}
	return challenge, true
}

func authAcknowledgement(data []byte, eventID string) (bool, string, bool) {
	return acknowledgement(data, eventID)
}

func eventAcknowledgement(data []byte, eventID string) (bool, string, bool) {
	return acknowledgement(data, eventID)
}

func acknowledgement(data []byte, eventID string) (bool, string, bool) {
	var frame []json.RawMessage
	if err := json.Unmarshal(data, &frame); err != nil || len(frame) < 3 {
		return false, "", false
	}
	var command, responseID string
	if json.Unmarshal(frame[0], &command) != nil || command != "OK" || json.Unmarshal(frame[1], &responseID) != nil || responseID != eventID {
		return false, "", false
	}
	var accepted bool
	if err := json.Unmarshal(frame[2], &accepted); err != nil {
		return false, "invalid acknowledgement", true
	}
	reason := ""
	if len(frame) >= 4 {
		_ = json.Unmarshal(frame[3], &reason)
	}
	return accepted, reason, true
}

func fail(operation string, err error) {
	fmt.Fprintf(os.Stderr, "%s: %v\n", operation, err)
	os.Exit(1)
}

// checkEOSEAuthHint verifies the NIP-67 "auth" hint in both directions on one
// connection.
//
// The unauthenticated REQ is deliberately kind-less. A filter naming a gated
// kind (4/14/15/1059) is rejected with CLOSED auth-required and never reaches
// EOSE, so a kind-less filter is the only way to observe the hint -- and it is
// the case that actually matters, because such a filter succeeds while silently
// omitting every withheld event.
//
// After AUTH the same filter must stop carrying the hint: the client has nothing
// left to unlock, and a hint that persists would send it in a loop.
func checkEOSEAuthHint(ctx context.Context, relayURL, authRelayURL, secretKey, pubkey string) error {
	conn, _, err := websocket.Dial(ctx, relayURL, nil)
	if err != nil {
		return fmt.Errorf("dial relay: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "NIP-67 probe complete")

	// NIP-67 requires the challenge to precede any EOSE carrying the hint, so
	// the first frame must be the AUTH challenge.
	challenge, err := readChallenge(ctx, conn)
	if err != nil {
		return err
	}

	hints, err := requestEOSEHints(ctx, conn, "nip67-pre")
	if err != nil {
		return err
	}
	if !containsString(hints, "auth") {
		return fmt.Errorf("unauthenticated kind-less REQ hints = %v, want them to contain %q", hints, "auth")
	}
	if !containsString(hints, "finish") {
		return fmt.Errorf("unauthenticated kind-less REQ hints = %v, want them to contain %q", hints, "finish")
	}

	authEvent := nip42.CreateUnsignedAuthEvent(challenge, pubkey, authRelayURL)
	if err := authEvent.Sign(secretKey); err != nil {
		return fmt.Errorf("sign AUTH event: %w", err)
	}
	authMessage, err := json.Marshal([]interface{}{"AUTH", authEvent})
	if err != nil {
		return fmt.Errorf("encode AUTH event: %w", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, authMessage); err != nil {
		return fmt.Errorf("send AUTH event: %w", err)
	}

	accepted, reason, matches, err := readAuthResult(ctx, conn, authEvent.ID)
	if err != nil {
		return err
	}
	if !matches {
		return fmt.Errorf("no acknowledgement for AUTH event %s", authEvent.ID)
	}
	if !accepted {
		return fmt.Errorf("AUTH rejected: %s", reason)
	}

	hints, err = requestEOSEHints(ctx, conn, "nip67-post")
	if err != nil {
		return err
	}
	if containsString(hints, "auth") {
		return fmt.Errorf("authenticated kind-less REQ hints = %v, want no %q hint", hints, "auth")
	}
	if !containsString(hints, "finish") {
		return fmt.Errorf("authenticated kind-less REQ hints = %v, want them to contain %q", hints, "finish")
	}

	fmt.Printf("NIP-67 auth hint present before AUTH and absent after (after=%v)\n", hints)
	return nil
}

// readChallenge reads frames until the AUTH challenge arrives.
func readChallenge(ctx context.Context, conn *websocket.Conn) (string, error) {
	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return "", fmt.Errorf("read relay challenge: %w", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		if challenge, ok := authChallenge(data); ok {
			return challenge, nil
		}
	}
}

// readAuthResult reads frames until the acknowledgement for authEventID arrives.
func readAuthResult(ctx context.Context, conn *websocket.Conn, authEventID string) (bool, string, bool, error) {
	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return false, "", false, fmt.Errorf("read AUTH acknowledgement: %w", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		accepted, reason, matches := authAcknowledgement(data, authEventID)
		if matches {
			return accepted, reason, true, nil
		}
	}
}

// requestEOSEHints issues a kind-less REQ and returns the hint array of its EOSE.
func requestEOSEHints(ctx context.Context, conn *websocket.Conn, subID string) ([]string, error) {
	request, err := json.Marshal([]interface{}{"REQ", subID, map[string]interface{}{"limit": 1}})
	if err != nil {
		return nil, fmt.Errorf("encode REQ: %w", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, request); err != nil {
		return nil, fmt.Errorf("send REQ: %w", err)
	}
	defer func() {
		closeMessage, _ := json.Marshal([]interface{}{"CLOSE", subID})
		_ = conn.Write(ctx, websocket.MessageText, closeMessage)
	}()

	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("read EOSE: %w", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		command, ok := frameCommand(data)
		if !ok {
			continue
		}
		switch command {
		case "EOSE":
			return parseEOSEHints(data)
		case "CLOSED":
			return nil, fmt.Errorf("relay rejected kind-less REQ: %s", string(data))
		}
	}
}

// parseEOSEHints extracts the NIP-67 hint array from an EOSE frame. A frame
// without a third element yields no hints, which is the pre-NIP-67 shape.
func parseEOSEHints(data []byte) ([]string, error) {
	var frame []json.RawMessage
	if err := json.Unmarshal(data, &frame); err != nil || len(frame) < 2 {
		return nil, fmt.Errorf("malformed EOSE frame: %s", string(data))
	}
	if len(frame) < 3 {
		return nil, nil
	}
	var hints []string
	if err := json.Unmarshal(frame[2], &hints); err != nil {
		return nil, fmt.Errorf("malformed EOSE hint array: %s", string(frame[2]))
	}
	return hints, nil
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
