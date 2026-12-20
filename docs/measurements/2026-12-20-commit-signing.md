# What a signed commit says and does when nobody can unlock the key, measured (gpg, ssh-keygen, pinentry, agents)

Measurement note of 2026-12-20, for GG-34 (DEVDESK-936): a commit of the git view that must be signed, when the key needs a passphrase and the commit runs with no terminal
(a session of its own, no standard input). No DevDesk behavior changes with this note: it records what the real signers printed and did, so that no sentence of the
view and no test is built on a guessed text. Same convention as `docs/measurements/2026-12-08-switch-cut-short.md`:
**Measured** = read from the output of the tool; **Derived** = computed from measured facts, with the reasoning shown; **Not measured** = not done, written as such.
Section numbers 1 to 12 are those of the plan (`DEVDESK-936-plan.md`, step 0); section 12 is corrected (see it); sections 13 onward are new.

## Conditions

| | |
|---|---|
| Machine | Linux 6.12 (Debian 13), amd64, a normal user |
| git | 2.47.3 (no other git binary on the machine: 2.32.7 was not run, see section 17) |
| gpg | GnuPG 2.4.7 with libgcrypt 1.11.0, gpg-agent and gpgsm of the same package |
| pinentry | 1.3.1: `pinentry-gnome3` (the default, which falls back to curses with no display, reported as `gnome3:curses`), `pinentry-curses` (set with `pinentry-program` when a test needs it), `pinentry-x11` present, never run with a display |
| ssh | OpenSSH_10.0p2 Debian-7+deb13u4, OpenSSL 3.5.7 |
| Environment of every command | `env -i` with `PATH`, `HOME` (a directory of the measurement), `LC_ALL=C`, `GNUPGHOME` (a directory of the measurement, 0700), `GIT_CONFIG_GLOBAL` (a file of the measurement), `GIT_CONFIG_SYSTEM=/dev/null`, `GIT_TERMINAL_PROMPT=0`; started under `setsid -w` with standard input `/dev/null`; no `SSH_AUTH_SOCK`, no `DISPLAY`, no `GPG_TTY` unless the section says so |
| Isolation | never `~/.gnupg`, never the agents of the user: every agent below was started by the measurement on its own home or socket and ended with it. (One slip, reported: a `git verify-commit` run outside the isolation made gpg create an empty `~/.gnupg/pubring.kbx` (32 bytes, the header of an empty keybox); it was removed, nothing else of `~/.gnupg` was touched) |
| Keys | gpg: ed25519, signing only, passphrase `s3cret`; ssh: ed25519 with passphrase `s3cret` and one without; x509: a self-signed RSA 2048 certificate made by `gpgsm --gen-key` |
| Repository | `git init`, one staged file, the global file below |
| A terminal | a pseudo-terminal pair held by the measuring program (Python `pty.openpty()`), the master drained and counted, a size of 24 x 80 set on the slave unless the section says otherwise; `GPG_TTY` is the slave's name and is set only where the section says so. It is never the controlling terminal of the command (`setsid`) |
| `<id>`, `<path>`, `<pid>`, `<fpr>` | placeholders for a key identifier, a path of the measurement, a process number and a fingerprint |
| Frozen in | the real-signer tests `internal/gitexec/signing_tty_linux_test.go` (sections 2, 3, 5, 9, 13, 15) and the harness `internal/testutil/gitrepo/signing.go` |

The global git file of the gpg runs:

```
[user]
	name = Test
	email = t@example.invalid
	signingkey = <fpr>
[commit]
	gpgsign = true
```

and of the ssh runs, the same with `signingkey = <path>/id_ed25519.pub` and

```
[gpg]
	format = ssh
```

## Measured: the plan's twelve

### 1. gpg, a key with a passphrase, nothing cached, no `GPG_TTY`

`git commit -q -m <message>` under `setsid`, standard input `/dev/null`: **exit 128, no HEAD, 1.0 s** (the agent starting is included).

```
error: gpg failed to sign the data:
[GNUPG:] KEY_CONSIDERED <fpr> 2
[GNUPG:] BEGIN_SIGNING H10
[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - - - - 1000/1000 -
gpg: signing failed: Inappropriate ioctl for device
[GNUPG:] FAILURE sign 83918950
gpg: signing failed: Inappropriate ioctl for device

fatal: failed to write commit object
```

Measured: the five lines the plan quoted are all there, in that order, with three more (`KEY_CONSIDERED`, `BEGIN_SIGNING` and the `gpg: signing failed:` line **twice**: once
inside git's wrapper after the `[GNUPG:]` lines, once after `FAILURE`; the two are the same text). A blank line comes before `fatal:`. The pinentry field reads `- - - -` for
"no tty name, no terminal type, no display, no locale": gpg passed none on. With `TERM=xterm` in the environment the third field becomes the type: `... gnome3:curses 1.3.1 - xterm - - 1000/1000 -`.

### 2. The same with `GPG_TTY` inherited

`GPG_TTY=/dev/pts/1` (the slave of the pty the measurement holds).

With the size of the pseudo-terminal left at 0 x 0 (what `pty.openpty()` gives) and no `TERM`:

```
error: gpg failed to sign the data:
[GNUPG:] KEY_CONSIDERED <fpr> 2
[GNUPG:] BEGIN_SIGNING H10
[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 /dev/pts/1 - - 20600/1000/5 1000/1000 -
gpg: signing failed: Screen or window too small
[GNUPG:] FAILURE sign 83886381
gpg: signing failed: Screen or window too small

fatal: failed to write commit object
```

exit 128, 1.2 s, **0 bytes on the master**. Measured: pinentry-curses **opened that terminal** (its name is in the launch line) and failed because it has no room; it drew nothing. A control built on a
terminal with no size therefore proves nothing: the test sets 24 x 80 (`TIOCSWINSZ`) and `TERM=xterm`.

With 24 x 80 and `TERM=xterm`:

```
error: gpg failed to sign the data:
[GNUPG:] KEY_CONSIDERED <fpr> 2
[GNUPG:] BEGIN_SIGNING H10
[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 /dev/pts/1 xterm - 20600/1000/5 1000/1000 -
gpg: signing failed: Timeout
[GNUPG:] FAILURE sign 83886142
gpg: signing failed: Timeout

fatal: failed to write commit object
```

exit 128 after **60.6 s** (the pinentry's own default timeout, nobody answered), **828 bytes on the master**: an alternate-screen switch (`ESC[?1049h`), a box and
`Please enter the passphrase to unlock the OpenPGP secret key:` followed by the user name and e-mail of the key. Measured: with `GPG_TTY` present the pinentry draws on that terminal and **waits for
a person**. With `pinentry-timeout 3` in `gpg-agent.conf` the same run ends after 3.6 s with the same text (`Timeout`); with `pinentry-timeout 1` the real-signer test's control ends in about 2 s.

The same with `GPG_TTY` **absent** but the pty and `TERM=xterm` present: exit 128, 1.2 s, **0 bytes** (text of section 1 with `xterm` in the type field).

### 3. An agent started from a terminal, then a client without `GPG_TTY`

The agent is started by a shell whose `GPG_TTY` is the pty (`GPG_TTY=<slave> TERM=xterm gpg-connect-agent updatestartuptty /bye`); the commit then runs with `GPG_TTY` unset:

```
error: gpg failed to sign the data:
[GNUPG:] KEY_CONSIDERED <fpr> 2
[GNUPG:] BEGIN_SIGNING H10
[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - xterm - - 1000/1000 -
gpg: signing failed: Inappropriate ioctl for device
[GNUPG:] FAILURE sign 83918950
gpg: signing failed: Inappropriate ioctl for device

fatal: failed to write commit object
```

exit 128, no HEAD, **0 bytes on the master**. Measured: the agent does not fall back to the terminal it was started on; what the client sends decides. `gpg-connect-agent` printed
`gpg-connect-agent: waiting for the agent to come up ... (8s)` on that first start, which a later start in the real-signer test did not repeat (the test's agent came up in about 2 s).

### 4. `DISPLAY` and `WAYLAND_DISPLAY`

`DISPLAY=:98`, no `GPG_TTY`, no X server there:

```
[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - - :98 - 1000/1000 -
gpg: signing failed: Inappropriate ioctl for device
```

exit 128: the display is passed on to the agent (third field), `pinentry-gnome3` cannot use it and falls back to curses, which has no terminal. With a real display a graphical window would open (Not measured, section 17).
`WAYLAND_DISPLAY=wayland-98` (with `XDG_RUNTIME_DIR=/nonexistent`):

```
[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - - - - 1000/1000 -
```

Measured: **gpg does not pass `WAYLAND_DISPLAY` on**: the line is the one of section 1. A pinentry started by the agent finds a Wayland display only in the environment of the agent itself.

### 5. A key cached beforehand

The cache is filled by a signature made through a loopback pinentry (`gpg --batch --pinentry-mode loopback --passphrase-fd 0 --local-user <fpr> --detach-sign`; the agent configured with
`allow-loopback-pinentry`). The agent's listing, `gpg-connect-agent "keyinfo --list" /bye`, answers before and after:

```
S KEYINFO <grip> D - - - P - - -
S KEYINFO <grip> D - - 1 P - - -
```

(the seventh word is the cached flag; the key is protected, `P`). Then the commit, no `GPG_TTY`, no terminal: **exit 0, the commit is made**, and its header reads

```
gpgsig -----BEGIN PGP SIGNATURE-----
```

`GPG_TTY=/dev/pts/999 DISPLAY=:98` inherited by a commit whose key is cached: exit 0 as well (a terminal that does not exist is harmless when nothing is asked).

### 6. A key that is not in the keyring

Empty keyring, `user.signingkey = <fpr>`:

```
error: gpg failed to sign the data:
gpg: keybox '<path>/pubring.kbx' created
gpg: skipped "<fpr>": No secret key
[GNUPG:] INV_SGNR 9 <fpr>
[GNUPG:] FAILURE sign 17
gpg: signing failed: No secret key

fatal: failed to write commit object
```

exit 128. The `keybox ... created` line (a first use of a home) carries a path; `gpg: skipped "<id>"` carries the text of `user.signingkey` as written (an e-mail address works as well).

### 7. `gpg.program` that cannot be run

A program that does not exist, by absolute path:

```
fatal: cannot exec '<path>': No such file or directory
error: gpg failed to sign the data:
(no gpg output)
fatal: failed to write commit object
```

A program given by name and absent from `PATH` (`PATH=/nonexistent`):

```
error: cannot run gpg: No such file or directory
error: gpg failed to sign the data:
(no gpg output)
fatal: failed to write commit object
```

A program that exists and exits 1 printing nothing:

```
error: gpg failed to sign the data:
(no gpg output)
fatal: failed to write commit object
```

All three exit 128 (`LC_ALL=C`). Measured: the plan quoted only the first line of the first text; the other lines are there.

### 8. ssh, an encrypted key, no agent, empty `SSH_ASKPASS`, no `DISPLAY`

```
error: Enter passphrase for "<path>": Load key "<path>": incorrect passphrase supplied to decrypt private key?

fatal: failed to write commit object
```

exit 128, no HEAD, 0.1 s. Measured: the prompt and the error end up on **one** line, the prompt not followed by a line break because nobody answered.

### 9. ssh and the askpass program

`DISPLAY=:98` and an **empty** `SSH_ASKPASS`:

```
error: ssh_askpass: exec(): No such file or directory?
Load key "<path>": incorrect passphrase supplied to decrypt private key?

fatal: failed to write commit object
```

The same with `SSH_ASKPASS_REQUIRE=never`:

```
error: Enter passphrase for "<path>": Load key "<path>": incorrect passphrase supplied to decrypt private key?
```

(the text of section 8: ssh consulted no askpass program). With an askpass **sentinel** (a script that appends a line to a file and prints nothing) inherited:

| Environment | The sentinel ran | Text |
|---|---|---|
| `SSH_ASKPASS=<sentinel>` + `DISPLAY=:98` | **yes** (`ASKPASS-RAN Enter passphrase for "<path>": `) | `error: Load key "<path>": incorrect passphrase supplied to decrypt private key?` |
| the same + `SSH_ASKPASS_REQUIRE=never` | no | the text of section 8 |
| the same + `SSH_ASKPASS_REQUIRE=force` | yes | as the first row |
| `SSH_ASKPASS=<sentinel>` + `SSH_ASKPASS_REQUIRE=force`, no `DISPLAY` | yes | as the first row |
| `SSH_ASKPASS=<sentinel>` + `SSH_ASKPASS_REQUIRE=never`, no `DISPLAY` | no | the text of section 8 |
| `SSH_ASKPASS=<sentinel>` + `SSH_ASKPASS_REQUIRE=prefer`, no `DISPLAY` | no | the text of section 8 (`prefer` also needs a display) |

All exit 128. Measured: a display alone is enough for an inherited askpass to run; `never` stops it in every row.

### 10. ssh, a missing key

```
error: Couldn't load public key <path>: No such file or directory?

fatal: failed to write commit object
```

exit 128. (`user.signingkey` names a `.pub` that is not there.)

### 11. `gpg.ssh.defaultKeyCommand`

A **local** `gpg.ssh.defaultKeyCommand` naming a sentinel, with `gpg.format=ssh` and no `user.signingkey`: the sentinel runs.

```
warning: gpg.ssh.defaultKeyCommand succeeded but returned no keys:  
error: user.signingKey needs to be set for ssh signing
fatal: failed to write commit object
```

Overridden by `GIT_CONFIG_COUNT=1`, `GIT_CONFIG_KEY_0=gpg.ssh.defaultKeyCommand`, `GIT_CONFIG_VALUE_0=` (empty): the sentinel does **not** run, and

```
error: cannot run : No such file or directory
warning: gpg.ssh.defaultKeyCommand failed:  
error: user.signingKey needs to be set for ssh signing
fatal: failed to write commit object
```

(both `warning:` lines end with two spaces: git prints the empty output after the colon).

### 12. What becomes of the pinentry when git is stopped: **corrected**

The plan wrote: "the pinentry survives (child of the agent), and is gone 6 to 34 s later" for a fake pinentry. Measured again, on a program that waits and on the real one, `SIGTERM` sent to the process group
of git (what the executor's stop does), the pinentry being the child of `gpg-agent` in the agent's own session (not git's group):

| Pinentry | Gone after the `SIGTERM` | Runs |
|---|---|---|
| the real `pinentry-curses`, on a held pseudo-terminal (the control of section 2) | **0.0 s, 1.0 s, 0.0 s, 1.0 s** (poll step of 1 s) | 4 |
| a fake that reads the Assuan connection and so sees the agent hang up (the `FakePinentry` of the harness) | **0.0 s** | 1 |
| a fake that sleeps (`sleep 300` in the shell script) and never reads the connection | **still there after 150 s**, and still there when the agent itself was ended with `gpgconf --kill gpg-agent` (62 s) | 2 |

Measured: **how long a pinentry survives the end of the signature depends on the pinentry**: the real curses one goes at once (the agent closes the connection and the program notices); a program that does not
watch its connection stays until its own timeout. The plan's "6 to 34 s" came from a fake of the second kind and is **not** a property of gpg-agent. Not measured: a graphical pinentry (gtk, qt, gnome3 with a display, mac),
which is the case a desktop user has (section 17). Derived for the design: "the pinentry survives esc" is true for some pinentry programs and must be worded as a limit ("a pinentry window may stay open"), not as a fact.

## Measured: new

### 13. ssh signing when an agent holds the key

An `ssh-agent` on a socket of the measurement, the encrypted key added with `ssh-add` (the passphrase given by a forced askpass script), `user.signingkey` naming the **public** key file, no askpass, no terminal:

```
Identity added: <path> (devdesk-test)
256 SHA256:<hash> devdesk-test (ED25519)
```

then the commit: **exit 0 in 0.02 s**, the header reads

```
gpgsig -----BEGIN SSH SIGNATURE-----
```

Also measured, same repository:
- an ssh key **without** a passphrase and no agent: exit 0, the commit carries an ssh signature;
- the agent running with **no key loaded** (`ssh-add -D`: `All identities removed.`) and the encrypted key, `SSH_ASKPASS=` and `SSH_ASKPASS_REQUIRE=never`: exit 128 with the text of section 8.

### 14. x509 (`gpg.format = x509`, gpgsm)

A self-signed certificate (`gpgsm --gen-key` with `Serial: random`, imported). The certificate is **not trusted** yet:

```
error: gpg failed to sign the data:
gpgsm: root certificate is not marked trusted
gpgsm: fingerprint=<fpr with colons>
gpgsm: DBG: BEGIN Certificate 'issuer':
gpgsm: DBG:      serial: <serial>
gpgsm: DBG:   notBefore: <date>
gpgsm: DBG:    notAfter: <date>
gpgsm: DBG:      issuer: CN=Test Signer,O=DevDesk Test,C=FR
gpgsm: DBG:     subject: CN=Test Signer,O=DevDesk Test,C=FR
gpgsm: DBG:   hash algo: 1.2.840.113549.1.1.11
gpgsm: DBG:   SHA1 Fingerprint: <fpr with colons>
gpgsm: DBG: END Certificate
gpgsm: after checking the fingerprint, you may want to add it manually to the list of trusted certificates.
gpgsm: can't sign using '<fpr>': Not trusted
[GNUPG:] INV_SGNR 10 <fpr>
[GNUPG:] INV_RECP 10 <fpr>

fatal: failed to write commit object
```

exit 128. After the loopback unlock of section 5 (which also let gpgsm mark the root as trusted: `gpgsm: root certificate has now been marked as trusted`) the commit is made and carries
`gpgsig -----BEGIN SIGNED MESSAGE-----`. Measured: x509 uses `gpgsm`, the same agent and the same pinentry; an untrusted certificate fails with its own text, which is **not** a passphrase failure.
The key `gpgsm --gen-key` made was **not protected** (the agent lists it with protection `C`, clear), and `gpgsm --change-passphrase` under loopback changed nothing: the text of an x509 key
that needs a passphrase is **not measured** (section 17); it is expected to be the one of section 1 with `gpgsm:` in place of `gpg:`, a Hypothesis.

### 15. The real `pinentry-curses` through `pinentry-program`, in the Go tests

`gpg-agent.conf` with `pinentry-program /usr/bin/pinentry-curses` and `pinentry-timeout 1`; the agent started by `gpg-connect-agent updatestartuptty` with `GPG_TTY=<slave>` and `TERM=xterm` in its environment; the
test process itself has `GPG_TTY=<slave>` and `TERM=xterm`; the pseudo-terminal is 24 x 80. `gitexec.Run` with the `Commit` profile: **exit 128, no HEAD, 0 bytes on the master**, and the stderr holds
`PINENTRY_LAUNCHED` (so the signature did reach the pinentry). The control, the raw `git commit` with `GPG_TTY=<slave>` added: bytes on the master (843 in the mutation run below, 828 by hand), exit 128 after the one-second timeout.
Mutation check (temporary, reverted): with `GPG_TTY` no longer dropped by the executor the test fails with `843 bytes reached the terminal named by GPG_TTY`; with `SSH_ASKPASS_REQUIRE=never` no longer set, the ssh test fails on
`ssh tried to start an askpass program` (the sentinel stays silent in that case because the executor's `SSH_ASKPASS=` is empty, so the sentinel alone cannot tell `never` from its absence: the text of section 9 is what does).
Whole test timings (setup of the home and the key included): 5.7 s for the terminal test, 0.3 s for the ssh test, 3.1 s for the two unlocked-key subtests.

### 16. Times

| Case | Time |
|---|---|
| gpg, passphrase needed, no terminal (sections 1, 3) | 1.0 to 1.6 s (agent start included) |
| gpg with `GPG_TTY` and nobody answering | 60.6 s (default), 3.6 s (`pinentry-timeout 3`) |
| ssh, passphrase needed, no askpass | about 0.1 s |
| ssh-agent holding the key | 0.02 s |

## Not measurable here, and why

### 17. Limits

- **A graphical pinentry** (gtk, qt, gnome3 with a display, `pinentry-mac`, gpg4win's, a WSL relay to the Windows host): the machine has no display. Sections 4 and 12 say only what was seen with no display. What a window does when the client passes `DISPLAY` and what happens to it when git is stopped is unknown.
- **git 2.32.7**: no binary other than 2.47.3 exists on this machine and none was built (the job `Git 2.32 (minimum)` builds one). The texts above are git's wrapper (`error: gpg failed to sign the data:`, `fatal: failed to write commit object`) and the signing programs' own lines; git 2.32 is older than the wording of `error: gpg failed to sign the data:` in some paths and than ssh signing (2.34), so the ssh sections do not apply to it.
- **An x509 key with a passphrase**: not produced (section 14); the untrusted and the unprotected cases are measured.
- **Other versions of the signers**: GnuPG 2.4.7, pinentry 1.3.1 and OpenSSH 10.0p2 only. OpenSSH 8.x does not word the prompt as `Enter passphrase for "<path>": ` (the plan's note); gpg 2.2 words the pinentry-less failure the same way, as far as known, which was not run.
- **macOS, native Windows**: writes are greyed there (D211). **WSL2** with gpg4win and an agent relayed from the host: not run.
- **`SSH_ASKPASS_REQUIRE`** needs OpenSSH 8.4; an older ssh ignores it (the empty `SSH_ASKPASS` still keeps the sentinel silent, section 9).
- **A hook that forges** any of these lines: the lines decide a sentence, never whether a commit was made (HEAD does).

## What changes the plan

1. Section 12: the pinentry does not always survive esc. The real `pinentry-curses` is gone within a second; only a program that does not watch its connection survives. The limit to write in `git-graph.md` (Q4) is "a pinentry that does not watch its connection, and a graphical one, may stay until its own timeout" rather than a measured 6 to 34 s.
2. Section 2: a pseudo-terminal with no size makes pinentry-curses fail silently with `Screen or window too small`; every control that needs a drawing sets 24 x 80 and `TERM`.
3. Section 4: `WAYLAND_DISPLAY` is not passed to the agent by gpg, so keeping it in the Commit environment (Q3) matters only for hooks and for an ssh askpass, not for gpg's pinentry.
4. Section 6 and 7: gpg and git print more than the plan's single lines (`gpg: keybox '<path>' created`, `(no gpg output)`, `error: cannot run gpg: ...`); any anchor built on the plan's lines still holds, since each is a whole line of the full text.
5. Section 14: an x509 failure from an untrusted certificate has its own text and is not a passphrase failure; the classifier must not read `gpgsm: can't sign using` as one.
