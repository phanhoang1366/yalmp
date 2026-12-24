#pragma once

#include <stdint.h>
#include <stddef.h>
#include <stdbool.h>

#define QUEUE_MAX 64
#define ADC_BATCH_SIZE 9
#define FRAME_MAX 2048
#define CONFIG_VERSION 1
#define DEFAULT_PREFIX "slopewatch/v1/nodes"

typedef struct {
    int version, port, env_s, health_s, capacity, max_age_s;
    int dht_pin, rain_pin, soil_pin;
    bool dht, rain, soil;
    char node_id[65], prefix[97], host[254], username[81], ssid[33];
    char wifi_password[64], mqtt_password[129];
} settings_t;

typedef struct {
    uint16_t raw, min, max;
    bool valid;
    int mv;
    unsigned errors;
} analog_t;

typedef struct {
    int64_t tick_ms, utc_ms;
    float temperature, humidity;
    bool dht_ok;
    unsigned attempts, success, checksum, timeouts, malformed;
    analog_t rain, soil;
    unsigned stack_free;
} sample_t;

typedef struct {
    sample_t items[QUEUE_MAX];
    unsigned head, count, expired, drops;
} backlog_t;

typedef struct {
    char line[FRAME_MAX + 1];
    size_t used;
    bool discard;
} frame_t;

typedef enum { DHT_OK, DHT_TIMING, DHT_CHECKSUM, DHT_INVALID } dht_result_t;
dht_result_t decode_dht(const uint16_t *high, size_t n, sample_t *sample);
void summarize_adc(analog_t *a, int samples[ADC_BATCH_SIZE]);
int frame_push(frame_t *frame, char c);
void offer(backlog_t *queue, const sample_t *sample, unsigned capacity);
void remove_oldest(backlog_t *queue);
void expire(backlog_t *queue, int64_t now, int max_age_s);
