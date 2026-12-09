# qrvt user guide

qrvt moves files from one computer to another through a screen and a camera. On the sending
computer it turns the files into a looping video of codes; you play the video full screen and film
it with a phone; on the receiving computer qrvt turns the recording back into the files. Nothing but
light crosses between the two machines.

**Before you rely on it**, read [Limits](limits.md): qrvt has been tested on real footage from one
phone, with transfers of up to about 19 MiB. Most of its behaviour is tested on a simulator.

## The steps

1. [Install](install.md) qrvt on both computers. No release is published yet; build it from source.
2. [Calibrate](calibrate.md) once for your screen and phone, to find the fastest settings that work.
3. [Encode and play](encode.md) the files as a video on the sending computer.
4. [Film](film.md) the video with the phone.
5. [Decode](decode.md) the recording on the receiving computer.

If something goes wrong, [Troubleshooting](troubleshooting.md) explains each of qrvt's messages and
what to do about it.

## In short

```sh
# sending computer
qrvt encode report.pdf photos/ -o transfer.mp4
# play transfer.mp4 full screen, looping, and film two loops of it with the phone

# receiving computer
qrvt decode recording.mov -o received/
```

## Pages

- [Installing](install.md)
- [Playing the stream](encode.md)
- [Filming the stream](film.md)
- [Decoding the recording](decode.md)
- [Calibrating](calibrate.md)
- [Troubleshooting](troubleshooting.md)
- [Limits: what has been tested](limits.md)

The design, the on-screen format and the security model are documented separately:
[DESIGN.md](../DESIGN.md), [FORMAT.md](../FORMAT.md) and [SECURITY.md](../SECURITY.md).
