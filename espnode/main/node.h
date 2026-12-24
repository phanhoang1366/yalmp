#pragma once
#include "model.h"
#include "cJSON.h"

extern settings_t active; // immutable after startup
extern bool configured;
extern char device_id[13];
extern char session_id[33];
extern uint32_t flash_bytes;

settings_t defaults(void);
bool valid_settings(const settings_t *s);
bool candidate(const cJSON *object, const settings_t *base, settings_t *next);
cJSON *public_settings(const settings_t *s);
bool load_settings(settings_t *s);
bool persist(const settings_t *s);

int64_t uptime_ms(void);
int64_t utc_ms(void);
void start_sensors(void);
sample_t latest_sample(void);
void start_network(void);
void prepare_restart(void);
void provision(void);

cJSON *channels(const settings_t *cfg, const sample_t *s);
cJSON *diagnostics(const sample_t *s);
cJSON *control(const char *reason);
cJSON *measurement(bool health, cJSON *data, int64_t tick, int64_t utc, uint64_t sequence);
cJSON *network_status(void);
cJSON *device_info(void);
cJSON *request(const char *line, bool unlocked, bool *restart);
void discard_stage(void);
void expire_stage(void);
