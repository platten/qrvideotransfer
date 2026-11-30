package main

import "errors"

// recordingsVar names the folder of the real-device harness's manifest.
const recordingsVar = "QRVT_RECORDINGS"

func realdeviceCommand(dir, only, tags string) (env, goArgs []string) { return nil, nil }

func realdevice(args []string) error { return errors.New("not yet") }
