#include "ssp.h"

#include <math.h>
#include <stdio.h>

uint16_t SSP_CRC16(const uint8_t *data, size_t len)
{
    uint16_t crc = 0xFFFFU;
    for (size_t i = 0; i < len; ++i)
    {
        crc ^= (uint16_t)data[i] << 8;
        for (unsigned int bit = 0; bit < 8U; ++bit)
        {
            uint16_t polynomial = (crc & 0x8000U) ? 0x1021U : 0U;
            crc = (uint16_t)((crc << 1) ^ polynomial);
        }
    }
    return crc;
}

static int AppendChecksum(char *buf, size_t capacity, int body_len)
{
    const size_t checksum_len = 7U;  /* Asterisk, four hex digits, CRLF. */
    if (body_len < 1 || (size_t)body_len >= capacity ||
        (size_t)body_len + checksum_len > SSP_MAX_FRAME_LENGTH)
        return -1;

    size_t remaining = capacity - (size_t)body_len;
    if (remaining <= checksum_len)
        return -1;

    uint16_t crc = SSP_CRC16((const uint8_t *)&buf[1], (size_t)body_len - 1U);
    int tail = snprintf(buf + body_len, remaining, "*%04X\r\n", (unsigned int)crc);
    return tail == (int)checksum_len ? body_len + tail : -1;
}

static int InRange(float value, float minimum, float maximum)
{
    return isfinite(value) && value >= minimum && value <= maximum;
}

int SSP_EncodeMotion(char *buf, size_t capacity, uint32_t seq, const MotionSnapshot_t *data)
{
    uint8_t flags = data->flags;
    long rms = 0, peak = 0, roll = 0, pitch = 0;

    /* Each axis is at most +/-2 g. Allow for the dynamic magnitude on all axes. */
    if ((flags & MOT_FLAG_VALID) && InRange(data->rms, 0.0f, 8.0f) &&
        InRange(data->peak, 0.0f, 8.0f) && InRange(data->roll, -180.001f, 180.001f) &&
        InRange(data->pitch, -90.001f, 90.001f))
    {
        rms = lroundf(data->rms * 1000.0f);
        peak = lroundf(data->peak * 1000.0f);
        roll = lroundf(data->roll * 1000.0f);
        pitch = lroundf(data->pitch * 1000.0f);
    }
    else
    {
        flags &= (uint8_t)~(MOT_FLAG_VALID | MOT_FLAG_VIBRATION | MOT_FLAG_IMPACT);
    }

    int len = snprintf(buf, capacity, "$SW,1,MOT,%lu,%lu,%ld,%ld,%ld,%ld,%u,%lu,%lu",
                       (unsigned long)seq, (unsigned long)data->timestamp_ms,
                       rms, peak, roll, pitch, (unsigned int)flags,
                       (unsigned long)data->vibration_events, (unsigned long)data->impact_events);
    return AppendChecksum(buf, capacity, len);
}

int SSP_EncodeEnvironment(char *buf, size_t capacity, uint32_t seq, const EnvironmentSnapshot_t *data)
{
    uint8_t valid = data->valid_mask;
    if (!InRange(data->temperature, -40.0f, 80.0f))
        valid &= (uint8_t)~ENV_VALID_TEMP;
    if (!InRange(data->humidity, 0.0f, 100.0f))
        valid &= (uint8_t)~ENV_VALID_RH;
    if (data->rain_raw > 4095U)
        valid &= (uint8_t)~ENV_VALID_RAIN;
    if (data->soil_raw > 4095U)
        valid &= (uint8_t)~ENV_VALID_SOIL;

    int len = snprintf(buf, capacity, "$SW,1,ENV,%lu,%lu,%ld,%ld,%u,%u,%u",
                       (unsigned long)seq, (unsigned long)data->timestamp_ms,
                       (valid & ENV_VALID_TEMP) ? lroundf(data->temperature * 100.0f) : 0L,
                       (valid & ENV_VALID_RH) ? lroundf(data->humidity * 100.0f) : 0L,
                       (valid & ENV_VALID_RAIN) ? (unsigned int)data->rain_raw : 0U,
                       (valid & ENV_VALID_SOIL) ? (unsigned int)data->soil_raw : 0U,
                       (unsigned int)valid);
    return AppendChecksum(buf, capacity, len);
}

int SSP_EncodeHeartbeat(char *buf, size_t capacity, uint32_t seq, uint32_t timestamp_ms,
                        uint32_t free_heap_bytes, uint8_t flags)
{
    int len = snprintf(buf, capacity, "$SW,1,HB,%lu,%lu,%lu,%u",
                       (unsigned long)seq, (unsigned long)timestamp_ms,
                       (unsigned long)free_heap_bytes, (unsigned int)flags);
    return AppendChecksum(buf, capacity, len);
}
