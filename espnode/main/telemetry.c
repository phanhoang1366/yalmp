#include "node.h"
#include <stdio.h>
#include <time.h>
#include <inttypes.h>
#include <math.h>
#include <string.h>

static void value(cJSON *j, const char *key, bool ok, double reading) {
    if (ok)
        cJSON_AddNumberToObject(j, key, reading);
    else
        cJSON_AddNullToObject(j, key);
}

cJSON *channels(const settings_t *cfg, const sample_t *s) {
    cJSON *j = cJSON_CreateObject();
    if (cfg->dht) {
        value(j, "temperature_c", s->dht_ok, round(s->temperature * 10) / 10);
        value(j, "humidity_percent", s->dht_ok, round(s->humidity * 10) / 10);
    }
    if (cfg->rain)
        value(j, "rain_raw", s->rain.valid, s->rain.raw);
    if (cfg->soil)
        value(j, "soil_raw", s->soil.valid, s->soil.raw);
    return j;
}

cJSON *diagnostics(const sample_t *s) {
    cJSON *j = network_status();
    cJSON_AddNumberToObject(j, "dht_attempts", s->attempts);
    cJSON_AddNumberToObject(j, "dht_success", s->success);
    cJSON_AddNumberToObject(j, "dht_checksum", s->checksum);
    cJSON_AddNumberToObject(j, "dht_timeouts", s->timeouts);
    cJSON_AddNumberToObject(j, "dht_malformed", s->malformed);
    cJSON_AddNumberToObject(j, "rain_errors", s->rain.errors);
    cJSON_AddNumberToObject(j, "soil_errors", s->soil.errors);
    cJSON_AddNumberToObject(j, "sensor_stack_free", s->stack_free);
    if (active.dht || active.rain || active.soil) {
        bool old = !s->tick_ms || uptime_ms() - s->tick_ms > active.env_s * 3000LL;
        cJSON_AddBoolToObject(j, "environment_stale",
                              old || !(s->dht_ok || s->rain.valid || s->soil.valid));
    }
    return j;
}

static cJSON *identity(void) {
    cJSON *j = cJSON_CreateObject();
    cJSON_AddNumberToObject(j, "schema_version", 1);
    cJSON_AddStringToObject(j, "node_id", active.node_id);
    cJSON_AddStringToObject(j, "source", "esp32");
    return j;
}

cJSON *control(const char *reason) {
    cJSON *j = identity();
    if (reason) {
        cJSON_AddBoolToObject(j, "online", !strcmp(reason, "connected"));
        cJSON_AddStringToObject(j, "reason", reason);
    } else {
        cJSON *caps = cJSON_AddObjectToObject(j, "capabilities");
        cJSON_AddBoolToObject(caps, "air_temperature", active.dht);
        cJSON_AddBoolToObject(caps, "relative_humidity", active.dht);
        cJSON_AddBoolToObject(caps, "surface_wetness", active.rain);
        cJSON_AddBoolToObject(caps, "soil_moisture", active.soil);
        cJSON_AddBoolToObject(caps, "accelerometer", false);
        cJSON_AddBoolToObject(caps, "location", false);
        cJSON_AddBoolToObject(caps, "pressure", false);
    }
    return j;
}

cJSON *measurement(bool health, cJSON *data, int64_t tick, int64_t utc, uint64_t sequence) {
    if (!utc || !sequence || !data || !data->child) {
        cJSON_Delete(data);
        return NULL;
    }
    time_t seconds = utc / 1000;
    struct tm date;
#ifdef _WIN32
    gmtime_s(&date, &seconds);
#else
    gmtime_r(&seconds, &date);
#endif
    char stamp[32], seq[24];
    strftime(stamp, sizeof stamp, "%Y-%m-%dT%H:%M:%S", &date);
    snprintf(stamp + 19, 13, ".%03dZ", (int)(utc % 1000));
    snprintf(seq, sizeof seq, "%" PRIu64, sequence);
    cJSON *j = identity();
    cJSON_AddStringToObject(j, "message_type", health ? "HEALTH" : "ENV");
    cJSON_AddStringToObject(j, "session_id", session_id);
    cJSON_AddStringToObject(j, "deployment_mode", "stationary");
    cJSON_AddRawToObject(j, "sequence", seq);
    cJSON_AddNumberToObject(j, "source_uptime_ms", tick);
    cJSON_AddStringToObject(j, "measured_at", stamp);
    cJSON_AddItemToObject(j, "data", data);
    return j;
}
