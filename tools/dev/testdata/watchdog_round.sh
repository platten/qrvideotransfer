# One round of setup.sh's bounded watchdog meeting its stop just after forking a sleep, for
# TestSetupShWatchdogEndsItsSleep (setup_test.go). The test passes the watchdog's own code, read
# from setup.sh, in the environment, and runs this file under each shell: sh, dash and bash.
#
#   WATCHDOG_TRAP  the watchdog's TERM trap line, verbatim
#   WATCHDOG_STOP  the watchdog's stop check after a fork, verbatim
#   LIMIT          the sleep's length in seconds: one no other process uses, so that a survivor can
#                  be found by its arguments
#   HOW            stopped: bounded's TERM reached the watchdog before the sleep's process ID was
#                  known, so b_stop is set and the stop check ends the sleep;
#                  trapped: it arrives just after, so the trap ends the sleep
#
# Either way the sleep is signalled within microseconds of its fork, before the child has exec'd
# sleep. The child is still a copy of this shell and holds the inherited TERM trap; under dash a
# TERM that lands then runs that copy's handler (which, with no b_sleep of its own, only sets
# b_stop) and is lost, and the sleep then runs its full LIMIT. A sleep left running after this
# script ends is the failure the test looks for.
set +e
b_sleep='' b_stop=''
eval "$WATCHDOG_TRAP"
sleep "$LIMIT" &
case $HOW in
stopped)
	b_stop=1
	b_sleep=$!
	eval "$WATCHDOG_STOP"
	;;
trapped)
	b_sleep=$!
	kill -TERM $$
	;;
*)
	echo "watchdog_round.sh: HOW must be stopped or trapped, not '$HOW'" >&2
	exit 2
	;;
esac
# Not reached when the watchdog's code ends this round, as it ends the watchdog, with exit 0.
echo "watchdog_round.sh: the watchdog's code did not end the round" >&2
exit 3
