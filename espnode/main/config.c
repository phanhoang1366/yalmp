#include "node.h"
#include <string.h>
#include <ctype.h>

settings_t defaults(void) {
    return (settings_t){
        .version = CONFIG_VERSION,
        .port = 8883,
        .env_s = 5,
        .health_s = 10,
        .capacity = 32,
        .max_age_s = 300,
        .node_id = "esp32-01",
        .prefix = DEFAULT_PREFIX,
        .dht = true,
        .rain = true,
        .soil = true,
        .dht_pin = 4,
        .rain_pin = 5,
        .soil_pin = 6,
    };
}

static bool identifier(const char *p, const char *extra) {
    if (!*p)
        return false;
    for (; *p; ++p)
        if (!isalnum((unsigned char)*p) && !strchr(extra, *p))
            return false;
    return true;
}

// ADC1 only, with GPIO3 (strapping) excluded. Keep the same safe set for DATA.
static bool pin(int n) { return n >= 1 && n <= 10 && n != 3; }

bool valid_settings(const settings_t *s) {
    if (s->version != CONFIG_VERSION)
        return false;
#define TERMINATED(field)                                                                          \
    if (!memchr(s->field, 0, sizeof s->field))                                                     \
    return false
    TERMINATED(node_id);
    TERMINATED(prefix);
    TERMINATED(host);
    TERMINATED(username);
    TERMINATED(ssid);
    TERMINATED(wifi_password);
    TERMINATED(mqtt_password);
#undef TERMINATED
    return identifier(s->node_id, "_.-") && identifier(s->host, ".-") && s->host[0] != '.' &&
           s->host[strlen(s->host) - 1] != '.' && !strstr(s->host, "..") &&
           identifier(s->prefix, "_.-/") && !strstr(s->prefix, "//") && s->prefix[0] != '/' &&
           s->prefix[strlen(s->prefix) - 1] != '/' && *s->ssid && strlen(s->wifi_password) >= 8 &&
           *s->username && *s->mqtt_password && s->port >= 1 && s->port <= 65535 && s->env_s >= 2 &&
           s->env_s <= 3600 && s->health_s >= 5 && s->health_s <= 3600 && s->capacity >= 1 &&
           s->capacity <= QUEUE_MAX && s->max_age_s >= 15 && s->max_age_s <= 86400 &&
           pin(s->dht_pin) && pin(s->rain_pin) && pin(s->soil_pin) && s->dht_pin != s->rain_pin &&
           s->dht_pin != s->soil_pin && s->rain_pin != s->soil_pin;
}

static bool copy_text(char *dest, size_t size, const cJSON *item) {
    if (!cJSON_IsString(item) || strlen(item->valuestring) >= size)
        return false;
    for (const unsigned char *p = (unsigned char *)item->valuestring; *p; ++p)
        if (*p < 32 || *p == 127)
            return false;
    memset(dest, 0, size);
    strcpy(dest, item->valuestring);
    return true;
}

#define TEXT_FIELDS(X) X(node_id) X(ssid) X(host) X(username) X(prefix)
#define NUMBER_FIELDS(X)                                                                           \
    X(port) X(env_s) X(health_s) X(capacity) X(max_age_s) X(dht_pin) X(rain_pin) X(soil_pin)
#define FLAGS(X) X(dht) X(rain) X(soil)

bool candidate(const cJSON *object, const settings_t *base, settings_t *s) {
    if (!cJSON_IsObject(object))
        return false;
    *s = *base;
    const cJSON *item;
    cJSON_ArrayForEach(item, object) {
        if (cJSON_GetObjectItemCaseSensitive(object, item->string) != item)
            return false;
#define MATCH(name) (strcmp(item->string, #name) == 0)
#define STRING(name)                                                                               \
    if (MATCH(name)) {                                                                             \
        if (!copy_text(s->name, sizeof s->name, item))                                             \
            return false;                                                                          \
        continue;                                                                                  \
    }
#define NUMBER(name)                                                                               \
    if (MATCH(name)) {                                                                             \
        if (!cJSON_IsNumber(item) || item->valuedouble != item->valueint)                          \
            return false;                                                                          \
        s->name = item->valueint;                                                                  \
        continue;                                                                                  \
    }
#define FLAG(name)                                                                                 \
    if (MATCH(name)) {                                                                             \
        if (!cJSON_IsBool(item))                                                                   \
            return false;                                                                          \
        s->name = cJSON_IsTrue(item);                                                              \
        continue;                                                                                  \
    }
        TEXT_FIELDS(STRING)
        STRING(wifi_password)
        STRING(mqtt_password)
        NUMBER_FIELDS(NUMBER)
        FLAGS(FLAG)
        return false;
    }
    // Never redirect a stored credential to a new service.
    if (strcmp(base->ssid, s->ssid) && !cJSON_HasObjectItem(object, "wifi_password"))
        return false;
    if ((strcmp(base->host, s->host) || base->port != s->port ||
         strcmp(base->username, s->username)) &&
        !cJSON_HasObjectItem(object, "mqtt_password"))
        return false;
    return valid_settings(s);
}

cJSON *public_settings(const settings_t *s) {
    cJSON *j = cJSON_CreateObject();
#define ADD_STRING(name) cJSON_AddStringToObject(j, #name, s->name);
#define ADD_NUMBER(name) cJSON_AddNumberToObject(j, #name, s->name);
#define ADD_FLAG(name) cJSON_AddBoolToObject(j, #name, s->name);
    TEXT_FIELDS(ADD_STRING)
    NUMBER_FIELDS(ADD_NUMBER)
    FLAGS(ADD_FLAG)
    cJSON_AddBoolToObject(j, "wifi_set", *s->wifi_password != 0);
    cJSON_AddBoolToObject(j, "mqtt_set", *s->mqtt_password != 0);
    return j;
}
