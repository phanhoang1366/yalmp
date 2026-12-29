# Black Pill sampling integrity and fault inspection

Phase C.4.1.3 covers F04 and the STM32 portion of F13. The baseline was commit `1d8318a`. Results here are host simulations and ARM builds. Physical timing, memory margins and end-to-end delivery still need a bench run.

## What a valid motion window establishes

A sample count establishes how many readings contributed to a statistic. Temporal validity also tests whether they arrived at plausible intervals over the intended observation period. At 100 Hz, 100 samples contain 99 intervals and nominally span 990 ms. A count alone could accept a window stretched by an acquisition outage.

[Initialization](../Core/Src/main.c) checks ADXL345 ID 0xE5 at I²C address 0x53 on PB6/PB7. Full-resolution ±2 g mode and BW_RATE 0x0A request 100 Hz. After 20 ms the task drains XYZ, clears the old flag and enables DATA_READY on INT1. PB14 rising EXTI15_10 runs at priority 6, within the FreeRTOS syscall range starting at 5. The [callback](../Core/Src/stm32f4xx_it.c) only signals the thread. The high-priority [motion task](../Core/Src/freertos.c) reads six bytes from DATAX0 with a 10 ms HAL timeout and converts signed axes at 0.0039 g/count.

The 1 kHz RTOS tick times waits. TIM11 provides a separate 1 ms HAL tick. Sample times are unsigned HAL ticks at successful signalled read completion, before the startup log or filter math. Modular subtraction handles rollover for these short intervals. No new clock, FIFO or interrupt work is needed. The device has no configured FIFO buffering. Unread output may be overwritten and the single flag can coalesce edges. Repeated XYZ values can also be genuine rest. Read timing cannot prove sample uniqueness, recover lost samples, or count physical conversions. Long interrupt masking can affect the tick itself.

### Timing rule

- Keep exactly 100 samples and the existing equal-weight RMS, peak, crest, roll, pitch and gravity filter coefficient 0.03093. First-to-last span must be **940–1040 ms inclusive**. This provisional ±50 ms band around 990 ms limits accumulated timing drift to about 5%.
- Check every adjacent interval, including between windows. Accept **4–16 ms inclusive**. The ±6 ms allowance accommodates tick quantization and several milliseconds of scheduling delay while rejecting a nominal skipped period of 20 ms. DHT22 scheduler locking, I²C and serial logging can affect this. Measure the real distribution before treating these engineering limits as validated.
- A longer interval discards the partial window and uses the new signalled reading as a fresh seed. A shorter interval discards the suspect reading too. Span rejection discards all 100 samples before detector evaluation. The mobile processors integrate over elapsed time and can accept 80% coverage. Copying that tolerance into a fixed-coefficient, equal-weight filter would change the observation duration and detector behavior.
- A wait error, 100 ms timeout or rejected timing sets overrun (8). A bus or sensor configuration failure sets I²C fault (16). Both can latch together. On timeout the task still reads XYZ to release a held-high INT1, discards the result, and waits for a new edge. Three missing edges with successful reads trigger reconfiguration. Three consecutive failed reads trigger peripheral recovery including bus clock pulses. A 250 ms retry delay bounds repeated failures. Startup drain reads never enter a window.
- A break clears the accumulator, peak, sample count, gravity initialization and both persistence streaks. The next accepted XYZ seeds gravity, so a stationary change during an outage can produce a new absolute angle without a false transient from the old estimate. A real impulse at reseeding can be missed. Qualification resumes only after a full valid window. The server installation reference is independent and untouched.
- Peak ≥0.10 g adds one impact per valid window with no cooldown. Three consecutive RMS windows ≥0.025 g activate vibration once. Five consecutive windows ≤0.012 g release it. Interrupted qualification starts over. Confirmed active state and totals survive internally. Missing data supplies no release evidence.

### Wire and storage behavior

The first fault stores an invalid snapshot with detection uptime and retained totals. Another snapshot during the outage is needed only for a new fault bit. A full valid window clears the latch. The independent USART6 task still sends the latest snapshot roughly once a second, clearing validity after 2500 ms. It can repeat a capture or miss a transient between transmissions. Use MCU counters to investigate brief faults. ENV and HB continue at roughly five seconds. USART1 remains the debug channel.

[SSP v1](../common/ssp-v1.md) still encodes zero placeholders with validity, impact and active bits clear. [Gateway parsing](../landslided/landslided/protocol.py) produces null measurements. [Gateway health](../landslided/landslided/health.py) drops the last-valid marker on invalid MOT. [Go storage](../server/store.go) uses numeric fields for freshness and valid captures for event deltas. [Inclination](../server/inclination.go) rejects invalid, faulty or missing angles. Connectivity and heartbeat can stay fresh while motion is unavailable. A consumer must check validity before treating a false active bit as recovery.

## Reproducible host checks

From the repository root with Python 3.11+ and host GCC or Clang, run the following.

```sh
python -B -m unittest discover -s Core/Tests -v
python -B common/mqtt_subscriber.py --fixtures
python -B -m unittest discover -s common/tests -v
```

[The harness](../Core/Tests/firmware.c) compiles the task bodies, snapshot store and SSP encoder against synthetic clocks, flags, reads and allocation results. Each case starts in a separate process. Both diagnostic settings run. The outage case exercises ENV and telemetry separately under stubs, without simulating scheduler concurrency. [The nominal trace](../Core/Tests/nominal.txt) came from the previous freertos.c using the same harness with REFERENCE defined. Compare 13 frames including checksums, normalizing only host newline translation. The trace covers rest, tilt, a jolt, sustained vibration and settling.

The original audit probe advances 10 ms per successful sample and inserts waits after sample 50. First sample occurs at tick 10. Below, span means first to last of the attempted 100 samples, including the gap. The new code never reports a combined window for rejected traces.

| Synthetic input | Samples offered | Span ms | Max interval ms | Old | New |
|---|---:|---:|---:|---|---|
| Uniform 10 ms | 100 | 990 | 10 | valid | valid |
| Alternating 8/12 ms | 100 | 992 | 12 | valid | valid |
| One 100 ms wait | 100 | 1090 | 110 | valid at tick 1100 | invalid, restart after 50 |
| Two 100 ms waits | 100 | 1190 | 210 | valid at tick 1200 | invalid, restart after 50 |
| One 16 ms step | 100 | 996 | 16 | valid | valid |
| One 17 ms step | 100 | 997 | 17 | valid | invalid |
| Uniformly distributed slow drift | 100 | 1041 | 11 | valid | invalid |

The previous firmware also produced flags 4 in host probes of the jitter, 16 ms, 17 ms and slow-drift cases. Three consecutive waits already forced reconfiguration in the original probe at 150 total successes and tick 2050 for the first valid result. The new task invalidates on the first timeout. Acquisition setup delays are excluded from the span comparisons.

An additional local integration check passed the detector interruption frame through the Python parser and gateway envelope into a temporary Go test overlay. The real decoder and SQLite store accepted the invalid record. It produced no last-valid entries, impact or vibration deltas, or usable inclination point. The overlay bypassed broker transport. The bench procedure below covers that remaining boundary.

## Startup and debugger inspection

CubeMX already enables heap_4 (24,576 bytes), level-2 stack checks, malloc failure hook and the high-water API. No pin, heap, stack, priority or generator changes are needed. Cube order creates one sensor mutex and five dynamic tasks. There are no other project-owned startup queues, semaphores, timers or event objects. Kernel readiness, sensor mutex, motion, environment and telemetry are required. Missing LED status or placeholder GPS tasks set diagnostic flags. The heap hook runs before CMSIS returns NULL, so only within the generated thread creation block does it record the failure and return for handle checks before scheduling. Revisit this boundary when adding any task. Idle and timer service resources belong to FreeRTOS.

Watch `runtimeFault` in the debugger. [Reason codes](../Core/Inc/runtime_fault.h) identify startup objects, scheduler return, runtime allocation failure, stack overflow, assertion, HAL error and HardFault. Detail is a raw task handle on overflow, line number for assertions, or CFSR on HardFault. Compare handles without dereferencing a damaged task. Fatal paths disable interrupts and halt with no logging, allocation or locks. The stopped LED toggle is only a clue. A static PC13 level cannot diagnose the cause. RAM state is lost on reset and severe stack damage can prevent the handler itself running. Inspect before resetting.

Build Debug with `SLOPE_STACK_DIAGNOSTICS=1` supplied as a compiler define in the existing STM32Cube workflow. By default this sampling is compiled out. The existing low-priority status task refreshes `stackMargins` every 500 ms when present. Inspect after startup, sustained sampling, faults and recovery. CMSIS stack sizes and osThreadGetStackSpace are bytes. Native uxTaskGetStackHighWaterMark returns words of four bytes on this target. heapFree is current free heap and heapMinimum is minimum-ever free heap, both bytes. A missing optional task has no meaningful margin. Use a debugger halt after the timing run because halting can introduce gaps.

| Task | Stack bytes | Priority | Work and static concerns (Debug function frames in bytes) | Minimum unused |
|---|---:|---|---|---|
| status | 512 | Low | LED, optional watermark scan, entry 16 | Unmeasured |
| motion | 2048 | High | Entry 40, processing 112, interruption 56, fault log 168, math and HAL | Unmeasured |
| environment | 1024 | Normal | Entry 80, logging 184 including a 112-byte buffer, DHT22 and ADC DMA | Unmeasured |
| GPS | 1536 | Normal | Placeholder delay, entry 16 | Unmeasured |
| telemetry | 2048 | Below normal | Entry 112, motion encoder 80, nested formatting and UART, static frame buffer | Unmeasured |

Compiler .su figures are individual frames. They exclude deeper library paths, interrupt stacking, floating-point context and RTOS switches. Debug motion processing previously used 104 bytes. No new floating-point formatting or per-sample allocation is introduced. Check environment logging and motion recovery especially. Do not infer safety from free heap or enlarge stacks without measuring.

| ARM image | Flash before → after, bytes | Linker RAM before → after, bytes |
|---|---:|---:|
| Debug | 64,700 → 64,260 | 31,680 → 31,752 |
| Release | 44,508 → 44,380 | 31,672 → 31,744 |
| Debug with stack diagnostics | 64,700 (original) → 64,588 | 31,680 (original) → 31,784 |

Measured in separate build directories with STM32Cube GNU ARM GCC 14.3.1 from the existing Debug compile database and link command. Release used the repository's -Os -g0 settings without DEBUG. Maps include the unchanged 0x6000-byte RTOS heap. The linked images contain both hooks and the fault record. Only the diagnostic image includes stackMargins. The target has 512 KiB flash and 128 KiB RAM. No CMake regeneration or board programming was performed.

## Black Pill bench checklist

Use a bench station with stable power, attached ADXL345, DHT22 and analog sensors, ST-Link, serial capture and the normal gateway. Use a test site for server checks. Save the firmware revision and log duration for each trial. Record before halting where possible.

| Test and extra equipment | Procedure and expected result | Record | Fail if |
|---|---|---|---|
| A · Idle, fixed mount | Run 15 minutes. Verify approximately one valid MOT per second and continuous ENV/HB. Inspect stackMargins after the run. | Valid and invalid counts, max gap, spans, stack minima, heap now/minimum, ENV/HB counts | Repeated unexplained invalidation, stalls, exhausted margins or falling free heap |
| B · Disturbance, tilt jig | Compare old and new builds on the same mount. Tap once, vibrate for several windows, raise and hold, then return to reference. | RMS, peak, valid flags, counter deltas, angles, onset and release windows | State changes without qualifying evidence, lost persistent tilt or material divergence from the original response |
| C · Interrupted sampling, lab Debug build | In a disposable build add a one-shot task delay of 120 ms after sample 50, outside any lock. Let the task resume. Expect invalidation, fresh accumulation and independent ENV/HB. | Fault flags, counters, gap, discarded count, first recovered tick | A bridged valid result, false event, starvation or recovery requiring reset |
| D · Reorientation, tilt jig and same injection | Extend the one-shot delay to 3 s. Move then settle the platform before reads resume. Keep the original server reference. | Before/after angles, reference ID, first valid peak and impact delta | Reacquisition alone triggers an impact, erases real angle change or changes the reference |
| E · End to end, broker observer and server | Repeat C with a multi-second pause spanning telemetry sends. Match USART6, MQTT and server observations by session, sequence and uptime. Expect invalid or stale, then valid. | MOT flags, null fields, freshness, event deltas, inclination eligibility and recovery time | Invalid data advances freshness or events, contributes inclination, or never recovers |

Watch `motionStats` for valid windows, interruptions, timeouts, XYZ errors, configuration attempts, interval/span errors, maximum observed gap, last completed span and gap, and last discarded count. An interruption counts broken acquisition runs, never physical events. The maximum gap updates on the next signalled success. An ongoing outage is visible in timeouts or retries. For a safe startup check in a disposable Debug build stop before the handle guards, set one required handle to zero and step to the halt. Inspect reason, then reset with the normal image. Use the host hook tests instead of exhausting RAM or corrupting stacks.
