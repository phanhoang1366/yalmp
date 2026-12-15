#ifndef SSP_H
#define SSP_H

#include <stddef.h>
#include "sensor_types.h"

/* Frame length includes CRLF. The encoder also writes a terminating NUL. */
#define SSP_MAX_FRAME_LENGTH 256U

#define SSP_HB_UART_TX_ERROR (1U << 0)

uint16_t SSP_CRC16(const uint8_t *data, size_t len);
int SSP_EncodeMotion(char *buf, size_t capacity, uint32_t seq, const MotionSnapshot_t *data);
int SSP_EncodeEnvironment(char *buf, size_t capacity, uint32_t seq, const EnvironmentSnapshot_t *data);
/* HB payload is free FreeRTOS heap bytes followed by status flags. */
int SSP_EncodeHeartbeat(char *buf, size_t capacity, uint32_t seq, uint32_t timestamp_ms,
                        uint32_t free_heap_bytes, uint8_t flags);

#endif
