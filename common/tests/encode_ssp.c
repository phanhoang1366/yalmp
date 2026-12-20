/* Host-side inputs for the successful frames in fixtures/ssp_v1.json. */
#include "ssp.h"
#include <stdio.h>
#include <stdlib.h>

static void emit(const char *frame, int length)
{
    if (length < 2 || frame[length - 2] != '\r' || frame[length - 1] != '\n')
        exit(EXIT_FAILURE);

    /* Hex keeps Windows text mode from translating the frame's CRLF. */
    for (int i = 0; i < length; ++i)
        printf("%02X", (unsigned char)frame[i]);
    putchar('\n');
}

int main(void)
{
    char frame[SSP_MAX_FRAME_LENGTH + 1];
    MotionSnapshot_t motion = {
        .rms = 0.011f, .peak = 0.044f, .roll = 1.5f, .pitch = -3.2f,
        .timestamp_ms = 124000, .vibration_events = 1, .impact_events = 2,
        .flags = MOT_FLAG_VALID
    };
    emit(frame, SSP_EncodeMotion(frame, sizeof frame, 10, &motion));
    EnvironmentSnapshot_t environment = {
        .temperature = 23.5f, .humidity = 74.1f, .rain_raw = 5000, .soil_raw = 1250,
        .timestamp_ms = 124500,
        .valid_mask = ENV_VALID_TEMP | ENV_VALID_RH | ENV_VALID_RAIN | ENV_VALID_SOIL
    };
    emit(frame, SSP_EncodeEnvironment(frame, sizeof frame, 11, &environment));
    emit(frame, SSP_EncodeHeartbeat(frame, sizeof frame, 12, 125000, 34968, SSP_HB_UART_TX_ERROR));
    motion.flags = MOT_FLAG_I2C_FAULT;
    emit(frame, SSP_EncodeMotion(frame, sizeof frame, 13, &motion));
    environment.temperature = -1.25f;
    environment.humidity = 60.0f;
    environment.rain_raw = 3050;
    environment.soil_raw = 1024;
    environment.timestamp_ms = 129500;
    emit(frame, SSP_EncodeEnvironment(frame, sizeof frame, 14, &environment));
    motion = (MotionSnapshot_t){
        .rms = 0.057f, .peak = 0.155f, .roll = 1.8f, .pitch = -3.6f,
        .timestamp_ms = 130000, .vibration_events = 2, .impact_events = 3,
        .flags = MOT_FLAG_VALID | MOT_FLAG_VIBRATION | MOT_FLAG_IMPACT
    };
    emit(frame, SSP_EncodeMotion(frame, sizeof frame, 15, &motion));
    return 0;
}
