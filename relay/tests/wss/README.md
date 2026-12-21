# Loopback subscription tests

These Playwright tests publish fresh signed events. Use a disposable local relay
and database. The tests require Node.js 22 or later, a TLS listener on a
127.0.0.1 port, and a certificate valid for that IP. Configure the relay's
`PUBLIC_URL` to match the listener for the NIP-42 challenge.

Run from this directory with the port and CA path for that listener.

```sh
npm ci --ignore-scripts
export NODE_EXTRA_CA_CERTS=/path/to/local-ca.pem
export NS_TEST_RELAY_URL=wss://127.0.0.1:35465/
npm test
```

The default test uses a kind-1 parent. For a relay with TLDR admission
enabled, run `NS_TEST_TLDR=1 npm test` to require a kind-2104 parent.
Both modes subscribe by the exact signed reply ID and kind 1111, wait for
EOSE, then publish on another socket. Both the publisher's OK and the
subscriber's matching EVENT must arrive within three seconds. The live test
never issues a readback. Separate tests cover reconnect replay, NIP-59
privacy, same-ID replacement, CLOSE and live-only filters. The TLDR run also
checks that retries of a signed thought and its deletion produce a single
live notification each, that a different author cannot delete the thought,
and that a fresh connection cannot replay it after deletion.
