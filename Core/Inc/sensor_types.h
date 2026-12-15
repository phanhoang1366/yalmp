#ifndef SENSOR_TYPES_H
#define SENSOR_TYPES_H

#include <stdint.h>

#define MOT_FLAG_VIBRATION (1U << 0)
#define MOT_FLAG_IMPACT    (1U << 1)
#define MOT_FLAG_VALID     (1U << 2)
#define MOT_FLAG_OVERRUN   (1U << 3)
#define MOT_FLAG_I2C_FAULT (1U << 4)

#define ENV_VALID_TEMP (1U << 0)
#define ENV_VALID_RH   (1U << 1)
#define ENV_VALID_RAIN (1U << 2)
#define ENV_VALID_SOIL (1U << 3)

typedef struct
{
    float rms;
    float peak;
    float roll;
    float pitch;
    float crest_factor;
    uint32_t timestamp_ms;
    uint32_t vibration_events;
    uint32_t impact_events;
    uint8_t flags;
} MotionSnapshot_t;

typedef struct
{
    float temperature;
    float humidity;
    uint16_t rain_raw;
    uint16_t soil_raw;
    uint32_t timestamp_ms;
    uint8_t valid_mask;
} EnvironmentSnapshot_t;

#endif
