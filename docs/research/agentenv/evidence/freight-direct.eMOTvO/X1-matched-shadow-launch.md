# X1 matched shadow: launch receipt

Worker launcher `--check` passed. The launcher verified and copied 23 files into the private seed store. Its catalog contained only seed `01a22655-3ec1-79b1-bdff-6e8f54771b9b`. The stock process set was unchanged. Registry data was bound read-only in the private mount namespace. Neither IP family had a default route.

The fresh service began serving at `09:41:39.830379171Z`. The server PID was `815812`, with start ticks `21472503`; registry PID was `815785`, and ublk PID was `815845`. Server, VMM, kernel and configuration hashes matched the launcher pins.

After checking the server PID and start ticks, the operator dispatched the existing shadow pilot with `sudo -n nsenter -t 815812 -n -m -- python3 -B "$SPOOL/kit/pilot.py" "$SPOOL/kit" "$SCOPE" "$RUN" direct-shadow`. The spool is `$HOME/f1-native-5080cc86ef22a5d7c8d107f39650275a6a6521a14cf42bf6bc09e816aa544834`. This receipt covers dispatch only.
