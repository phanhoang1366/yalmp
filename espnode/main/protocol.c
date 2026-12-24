#include "node.h"
#include <string.h>

static settings_t staged;
static int stage_id;
static int64_t deadline;

void discard_stage(void) {
    memset(&staged, 0, sizeof staged);
    stage_id = 0;
}

void expire_stage(void) {
    if (stage_id && uptime_ms() >= deadline)
        discard_stage();
}

// Limit parser recursion even for malformed frames. cJSON strings cannot contain NUL.
static bool shallow(const char *line) {
    int depth = 0;
    bool quoted = false;
    for (const char *p = line; *p; p++) {
        if (quoted && *p == '\\') {
            if (!*++p || !strncmp(p, "u0000", 5))
                return false;
        } else if (*p == '"')
            quoted = !quoted;
        else if (!quoted && (*p == '{' || *p == '[')) {
            if (++depth > 2)
                return false;
        } else if (!quoted && (*p == '}' || *p == ']')) {
            if (--depth < 0)
                return false;
        } else if ((unsigned char)*p < 32 && quoted)
            return false;
    }
    return !depth && !quoted;
}

static cJSON *field(const cJSON *o, const char *key) {
    return cJSON_GetObjectItemCaseSensitive(o, key);
}

static bool matches(const cJSON *o, const char *key, const char *text) {
    const char *s = cJSON_GetStringValue(field(o, key));
    return s && !strcmp(s, text);
}

// Batch statistics belong to the USB snapshot only. diagnostics() also feeds MQTT HEALTH.
static void adc_stats(cJSON *reply, const char *key, const analog_t *a) {
    if (!a->valid)
        return;
    cJSON *stats = cJSON_AddObjectToObject(reply, key);
    cJSON_AddNumberToObject(stats, "min", a->min);
    cJSON_AddNumberToObject(stats, "median", a->raw);
    cJSON_AddNumberToObject(stats, "max", a->max);
    cJSON_AddNumberToObject(stats, "spread", a->max - a->min);
}

static cJSON *sensors(void) {
    sample_t s = latest_sample();
    cJSON *j = diagnostics(&s);
    cJSON_AddItemToObject(j, "values", channels(&active, &s));
    if (active.rain)
        adc_stats(j, "rain_adc", &s.rain);
    if (active.soil)
        adc_stats(j, "soil_adc", &s.soil);
    if (s.rain.valid && s.rain.mv >= 0)
        cJSON_AddNumberToObject(j, "rain_mv", s.rain.mv);
    if (s.soil.valid && s.soil.mv >= 0)
        cJSON_AddNumberToObject(j, "soil_mv", s.soil.mv);
    if (s.tick_ms)
        cJSON_AddNumberToObject(j, "age_ms", uptime_ms() - s.tick_ms);
    cJSON_AddNumberToObject(j, "env_s", active.env_s);
    return j;
}

cJSON *request(const char *line, bool unlocked, bool *restart) {
    *restart = false;
    expire_stage();
    cJSON *req = shallow(line) ? cJSON_ParseWithOpts(line, NULL, true) : NULL;
    cJSON *id = field(req, "id");
    cJSON *reply = cJSON_CreateObject(), *data = NULL;
    const char *error = NULL;
    bool valid = cJSON_IsNumber(id) && id->valueint >= 1 && id->valuedouble == id->valueint;
    cJSON_AddNumberToObject(reply, "v", 1);
    cJSON_AddNumberToObject(reply, "id", valid ? id->valueint : 0);
    const cJSON *item;
    cJSON_ArrayForEach(item, req) {
        if (!item->string || field(req, item->string) != item)
            valid = false;
    }
    if (!valid || cJSON_GetNumberValue(field(req, "v")) != 1 || !cJSON_IsString(field(req, "op"))) {
        error = "bad_request";
    } else if (matches(req, "op", "hello") || matches(req, "op", "device_info")) {
        data = device_info();
        cJSON_AddBoolToObject(data, "provisioning", unlocked);
    } else if (matches(req, "op", "status") || matches(req, "op", "sensor_read")) {
        data = sensors();
        cJSON_AddBoolToObject(data, "provisioning", unlocked);
    } else if (!unlocked)
        error = "locked";
    else if (matches(req, "op", "get_config"))
        data = public_settings(&active);
    else if (matches(req, "op", "set_config")) {
        discard_stage();
        if (!candidate(field(req, "config"), &active, &staged)) {
            discard_stage();
            error = "invalid_settings";
        } else {
            stage_id = id->valueint;
            deadline = uptime_ms() + 30000;
        }
    } else if (matches(req, "op", "save")) {
        if (!stage_id || cJSON_GetNumberValue(field(req, "stage")) != stage_id)
            error = "no_stage";
        else if ((!configured || memcmp(&staged, &active, sizeof active)) && !persist(&staged))
            error = "storage";
        else
            *restart = true;
        discard_stage();
    } else if (matches(req, "op", "factory_reset")) {
        if (!matches(req, "confirm", "ERASE"))
            error = "confirmation_required";
        else if (!persist(NULL))
            error = "storage";
        else
            *restart = true;
        discard_stage();
    } else if (matches(req, "op", "reboot"))
        *restart = true;
    else
        error = "unknown_operation";
    cJSON_AddBoolToObject(reply, "ok", !error);
    if (error)
        cJSON_AddStringToObject(reply, "error", error);
    if (data)
        cJSON_AddItemToObject(reply, "data", data);
    cJSON_Delete(req);
    return reply;
}
