---
title: An AI got eyes and a neck for the price of a cheap camera
date: 2026-12-27
summary: "majestic gained an MCP server, so an assistant connects straight to the camera, turns its head and has it follow. Eight stock firmwares now run in the emulator as far as RTSP video, one of them with its own people detection. Linux 7.3 reached Fullhan, the Ingenic A1 arrived, and a bricked SigmaStar can be recovered from a browser."
author: OpenIPC team
---

## An AI got eyes and a neck for the price of a cheap camera

majestic gained [an MCP server](https://github.com/OpenIPC/wiki/blob/master/en/majestic-ai-assistant.md). An assistant
such as Claude connects straight
to the camera: it sees what the camera sees, turns its head, aims at a point
in the picture, and can ask the camera to follow a person, a vehicle, a cat or
a dog. The server runs inside the camera, on the same processor as the video.

That is where it differs from what already exists. An MCP server sitting
outside commands a camera blind: it does not know where the head is, whether
it is moving, what the camera sees, or why an order did not take. This server
lives beside that state and hands it over: `see` returns a frame together with
whoever the camera recognised in it; `status` says what the camera can do,
what it is doing and why something is unavailable; `wait_for_event` waits up
to 45 seconds for a subject to appear or be lost; `stop` halts the head and
ends following.

It runs on cameras with a neural processor under the `ultimate` image:
SigmaStar SSC378DE, SSC338Q, SSC30KD and SSC30KQ; HiSilicon Hi3516CV610 and
CV613; Goke GK7205V500, V510 and V530; Novatek NT98566; Rockchip RV1126 and
RV1109.

## Stock cameras now run in the emulator, as far as a picture

Studying someone else's camera no longer requires owning it. This week
qemu-bench took eight stock firmwares as far as RTSP video: the Anjoy MC800G,
MC-H12S, MC-J10, MC-K45 and MC-J86, the two-sensor MC-040-4G, a pair on the
SSC385 and SSC385D, and the Vatilon IF26C53 on Fullhan. All of them factory
images, run whole, from boot to stream.

Past the picture: the stock MC-H12S runs its own people detection in the
emulator. The IPU runs a network's graph on infinity6c, on Ifado and on
infinity6e, with the IPU version worked out from the die.

A new maker arrived as well: Molchip's FY01 and FY10P recorder chips, modelled
from the mask ROM to the screen. There is also an Ingenic A1 recorder with
Ethernet, SATA, the VC8000D decoder, a display and a clock, a Reolink E1 Pro
board, and the DSP of Goke's GK710xS, on which both the vendor's media stack
and majestic run.

## Linux 7.3 reached Fullhan, and the Ingenic A1 arrived

The FH8626V100 was the one Fullhan image still on a 4.19 kernel with V4L2
drivers and divinus. It now runs Linux 7.3.11 with majestic, on open modules
and libraries, and on the split NOR layout. QR-code onboarding, sound output,
the 3A daemon and the ARC firmware went with divinus.

The Ingenic A1 is a new family of recorder chips: five parts under one image,
NOR and NAND. The same 7.3.11 kernel, open media drivers, and a twin exercised
in CI on our own U-Boot.

## Plates read twice as fast on the same machine

nvr is a recorder that runs on an ordinary computer, and its plate reading
was done by the processor. It now hands that work to the parts already inside
a modern Intel processor: the built-in graphics, and the separate unit meant
for neural networks.

On the test machine six streams of plates ran like this: 149 to 161 frames a
second on the processor, 216 on the built-in graphics, 276 on the neural
unit. The same plates are read either way — 512 out of 600 against the
processor's 506.

If the machine has no such part, or a driver refuses or goes quiet for half a
minute, the work returns to the processor by itself, and the detection page
shows what is reading the plates and why.

## openvqe: open echo cancellation and noise reduction

A new repository for speech audio. The GTCRN network was rewritten in 16-bit
integers: on a Hi3516EV300 it takes 9.8% of the processor instead of 96. The
integer engine is meant for chips without floating-point arithmetic, and it
became a third faster again. Beside the networks there is a high-pass filter,
gain control and a limiter, and the removal of echo that no linear filter
finds.

Quality is scored by word error rates with confidence intervals, and compared
by HiSilicon generation against the vendor's TalkVQE V2.

## Sound had the week's attention

AAC and Opus bitrates became settings, and speech in Opus sounds better for
less processor. AAC at 48 kHz keeps sound up to 20 kHz, noise shaping is back
and the encoder is smaller. The codec can be chosen in the RTSP request with
`?audio=`, and a repeated DESCRIBE picks its own. Frames of encoded audio no
longer come out of order.

On Novatek, noise reduction and echo cancellation work while the speaker
plays, together with the codec's gain, boost and level control. On
Grainmedia's GM8135 and GM8136 the microphone and the speaker work, with four
faults fixed in the vendor's audio driver. vigil serves sound on every
platform that has an output, and encodes AAC for RTMP pushes.

## Two new SigmaStar families

Ifado (SSC373, SSC375) and Ifliegen (SSC385, SSC385D, SSC387) run majestic out
of the box: motion detection, raw snapshots, hue and saturation bending the
tuning file's curves, and on Ifado an IPU that runs a network's graph. The
whole media stack of both families builds from source. ipctool recognises
them, along with the SC535HAI and GC8613 sensors.

## Cameras with more than one lens

Two-sensor cameras are now driven by one set of `lenses.*` settings, shared
between SigmaStar's mercury6 and Novatek. The pictures can be stacked, set
side by side, or stitched into a panorama. The seam between them is blended:
on mercury6 the crossing takes 128 columns. Where the lenses sit at different
heights, `lenses.raise` lines the pictures up. Privacy masks and noise
reduction work on both lenses, and each lens has an IR-cut filter with pins of
its own. On mercury6 the panorama runs at 25 frames a second, and stays on
offer even when its stitch file is away.

On the Xiongmai V200 the IPG-X6-WEQ2 was worked out. The board carries three
sensors rather than two: a fixed one on MIPI and two more in the moving head,
sharing one DVP input. Only one of those two can send at a time, so the
firmware silences the sensors the layout does not name — otherwise the DVP
channel stalled after a frame or two. The head's lenses change places while
the stream runs, in the gap between two frames, and the change can be made
over HTTP.

## vigil: finding what went missing, RTMP and XMEye

The AI section gained a search for lost things: when an object went is looked
up in a camera's recording. The recorder both publishes and pulls RTMP
streams, with AAC from the camera's sound or with silence. XMEye logs in and
plays a nine-way split. HLS cameras are supported as experimental. Eight
network cameras fit on a hi3520dv200, and the memory split is checked before
the platform starts.

## A bricked SigmaStar comes back from a browser

On SigmaStar chips the debug console pads double as devices on an I2C bus: TX
becomes the data line, RX the clock. One address opens a bridge to the flash
chip, another reaches the processor's own registers. This is done in hardware,
so they answer even when the camera has no bootloader left.

defib uses that: with a CH347T programmer it reads, restores and writes the
flash of the SSC333, SSC335 and SSC337. The bridge survives a reset of the
processor and keeps the boot ROM away from the flash, so nothing else writes
to the chip while the work goes on.

The defib web page does the same with nothing installed: the browser talks to
the programmer directly. It takes a full copy of the flash first and waits for
confirmation that the file was saved — writing stays disabled until then. Then
it writes either OpenIPC's bootloader, checked against its hash, or your own
copy back. Block zero is erased first and written last, every block is read
back, and an image is refused if it lacks the right signature or belongs to
another die.

## The site: chips, projects, boards

The recommended chip list at `/supported-hardware/featured` was replaced. It
holds seven chips, each with an NPU and an Ultimate image that detects objects
on it: the GK7205V510, SSC377D, SSC378DE and the Hi3516CV610 in its -20S,
-20G, -00S and -00G variants. Beside them a table: memory, NPU, object
detection, a link to the installation guide. SigmaStar's NPU is given as
"about 1 TOPS" — the number is not the maker's. The previous list was mostly
end-of-life chips with no NPU; they remain on the full list.

The ecosystem page gained fifteen projects and a Labs section — the things
still on the bench. There is a meter that stands beside a colour chart and
reports brightness, colour temperature and flicker, so a script can tune the
camera from them. An open voice engine for camera microphones, in place of
each chip vendor's binary and measured against them on the same recordings. A
decoder for SVAC3, China's draft surveillance video standard, which newer
HiSilicon chips can already encode. A licence server for protected video. A
handheld meter for glass-to-glass latency: it flashes an LED in front of the
camera, times when the light reaches the screen, and announces each flash over
Wi-Fi so others can measure against it. And a low-latency decoder on a cheap
Zynq-7010 board — H.264 in over Ethernet, HDMI out, 720p60 already running.

Majestic's licence is named correctly now — the Majestic EULA in place of
Prosperity.

The board catalogue gained Vatilon (Huishi), Uniview, VStarcam and Tiandy,
Hikvision's lettered chip codes were decoded, and a board and its PCB name
each other. On the Wall an owner describes their camera and names its board;
ten cameras earn stars, and twenty, with one piece of hardware counting once.
The firmware explorer shows which chips a build fits.

## Also

Thirty-five repositories saw work this week: 699 pull requests were merged,
and the rest arrived as direct commits.

- **the wiki** documented choosing an audio codec, sampling rate and bitrate,
  the maxQp ceilings for a stream that runs over its rate, people detection on
  the Fullhan FH885xV200, exposure compensation and night gain ranges on
  Novatek, and installing on an oQo ICF001 and a Fullhan PB1.
- **linux** took two hundred and fifty-four changes: device tree overlays by
  `dtoverlay=` on Rockchip, a TRENDnet board on the GM8126, an OV9710 sensor
  driver, and Grainmedia fixes.
- **majestic** also brought overlays to the same behaviour on every platform,
  gave Rockchip's RV1126 motion detection and `jpeg.qfactor`, and the
  Hi3516CV300 HLG and picture profiles.
- **majestic-webui** shows a photocell on the ADC as wired, can send firmware
  to a camera in pieces when it has nowhere to put it, and puts another
  camera's picture beside this one's.
- **devourer** fixed powering Realtek chips down as USB goes away, reads CCK
  power from the AGC report, and takes 5 GHz transmit power from the eFuse.
- **openxiongmai** removed the red cast in low light on the XM530V200, added a
  slow shutter and measured colour against a chart; **opensigmastar** built
  the media stacks of infinity6, infinity6c, Ifado and Ifliegen from source.
- **website** also recorded the catalogue's statuses as of 20 December, added
  Qodo to the partners, checks a whole dump sent as firmware before publishing
  it, and serves board photographs as WebP; **ipctool** learnt to tell an
  IMX335 in line WDR from an IMX347 and to find the second sensor on NT98566
  boards.
- Models, drivers and audio: **openvqe**, **opennovatek**, **openhisilicon**,
  **openfullhan**, **openingenic**, **sensors**, **mt7601u**, **fdk-aac**,
  **realtek-wlan** and **rda-wlan**.
- Tools and boards: **defib**, **coupler**, **builder**, **qemu-bench** and
  **colorchecker-rig**.
- Firmware and applications: **u-boot**, **firmware**, **viewer**,
  **cerberus**, **nvr**, **motors**, **aviateur**, **xmupdates** and
  **anjoyupdates**.
