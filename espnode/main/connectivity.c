#include "node.h"
#include "esp_crt_bundle.h"
#include "esp_netif_sntp.h"
#include "esp_wifi.h"
#include "esp_system.h"
#include "mqtt_client.h"
#include <stdatomic.h>
#include <string.h>
#include <sys/time.h>

static atomic_bool stopping, stopped;
static atomic_bool wifi, synced, connected, connecting, announce;
static atomic_uint connections, disconnects, reason, submitted, acknowledged, deleted, failures;
static atomic_uint buffered, expired, drops, stack_free;
static esp_mqtt_client_handle_t client;
static backlog_t backlog;
static uint64_t sequence;

int64_t utc_ms(void) {
    if (!synced)
        return 0;
    struct timeval now;
    gettimeofday(&now, NULL);
    return now.tv_sec * 1000LL + now.tv_usec / 1000;
}

static void synchronized_time(struct timeval *now) {
    synced = now->tv_sec >= 1704067200; // refuse an unset RTC
}

static void link_event(void *arg, esp_event_base_t base, int32_t id, void *event) {
    if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        wifi = true;
        connecting = false;
    } else if (base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) {
        reason = ((wifi_event_sta_disconnected_t *)event)->reason;
        disconnects++;
        wifi = false;
        connecting = false;
    }
}

static void mqtt_event(void *arg, esp_event_base_t base, int32_t id, void *data) {
    switch (id) {
    case MQTT_EVENT_CONNECTED:
        connections++;
        announce = true;
        connected = true;
        break;
    case MQTT_EVENT_DISCONNECTED:
        connected = false;
        break;
    case MQTT_EVENT_PUBLISHED:
        acknowledged++;
        break;
    case MQTT_EVENT_DELETED:
        deleted++;
        announce = true;
        break;
    case MQTT_EVENT_ERROR:
        failures++;
        break;
    default:
        break;
    }
}

static unsigned pending(void) {
    unsigned done = acknowledged + deleted, sent = submitted;
    return sent > done ? sent - done : 0;
}

cJSON *network_status(void) {
    cJSON *j = cJSON_CreateObject();
    wifi_ap_record_t ap;
    cJSON_AddBoolToObject(j, "wifi_connected", wifi);
    if (wifi && esp_wifi_sta_get_ap_info(&ap) == ESP_OK)
        cJSON_AddNumberToObject(j, "rssi", ap.rssi);
    else
        cJSON_AddNullToObject(j, "rssi");
    cJSON_AddNumberToObject(j, "wifi_disconnects", disconnects);
    cJSON_AddNumberToObject(j, "wifi_last_reason", reason);
    cJSON_AddBoolToObject(j, "clock_synced", synced);
    cJSON_AddBoolToObject(j, "mqtt_connected", connected);
    cJSON_AddNumberToObject(j, "mqtt_submitted", submitted);
    cJSON_AddNumberToObject(j, "mqtt_acknowledged", acknowledged);
    cJSON_AddNumberToObject(j, "mqtt_pending", buffered + pending());
    cJSON_AddNumberToObject(j, "mqtt_expired", expired + deleted);
    cJSON_AddNumberToObject(j, "mqtt_capacity_drops", drops);
    cJSON_AddNumberToObject(j, "mqtt_reconnects", connections ? connections - 1 : 0);
    cJSON_AddNumberToObject(j, "mqtt_failures", failures);
    cJSON_AddNumberToObject(j, "free_heap_bytes", esp_get_free_heap_size());
    cJSON_AddNumberToObject(j, "publisher_stack_free", stack_free);
    return j;
}

static void topic(char out[200], const char *suffix) {
    snprintf(out, 200, "%s/%s/%s", active.prefix, active.node_id, suffix);
}

static void start_mqtt(void) {
    char status[200], id[24];
    topic(status, "status");
    snprintf(id, sizeof id, "sw-%s", device_id);
    cJSON *will = control("connection_lost");
    char *body = cJSON_PrintUnformatted(will);
    cJSON_Delete(will);
    if (!body) {
        failures++;
        return;
    }
    esp_mqtt_client_config_t cfg = {
        .broker.address = {.hostname = active.host,
                           .port = active.port,
                           .transport = MQTT_TRANSPORT_OVER_SSL},
        .broker.verification.crt_bundle_attach = esp_crt_bundle_attach,
        .credentials = {.username = active.username,
                        .client_id = id,
                        .authentication.password = active.mqtt_password},
        .session = {.protocol_ver = MQTT_PROTOCOL_V_3_1_1,
                    .keepalive = 30,
                    .last_will = {.topic = status, .msg = body, .qos = 1, .retain = 1}},
        .network = {.timeout_ms = 5000, .reconnect_timeout_ms = 5000},
        .outbox.limit = 8192,
        .buffer.size = 2048,
    };
    client = esp_mqtt_client_init(&cfg);
    cJSON_free(body);
    if (!client ||
        esp_mqtt_client_register_event(client, ESP_EVENT_ANY_ID, mqtt_event, NULL) != ESP_OK ||
        esp_mqtt_client_start(client) != ESP_OK) {
        if (client)
            esp_mqtt_client_destroy(client);
        client = NULL;
        failures++;
    }
}

static bool send_json(const char *suffix, cJSON *message, bool retain) {
    char path[200];
    topic(path, suffix);
    char *body = cJSON_PrintUnformatted(message);
    cJSON_Delete(message);
    int rc = body ? esp_mqtt_client_enqueue(client, path, body, 0, 1, retain, true) : -1;
    cJSON_free(body);
    if (rc < 0) {
        failures++;
        return false;
    }
    submitted++;
    return true;
}

// Bound USB reboot latency even if the network task is blocked. On timeout the will applies.
void prepare_restart(void) {
    if (!connected)
        return;
    stopping = true;
    for (int i = 0; i < 20 && !stopped; i++)
        vTaskDelay(pdMS_TO_TICKS(50));
}

static void publisher(void *arg) {
    int64_t retry = 0, next_health = 0, seen = 0, next_client = 0;
    unsigned wait = 1;
    bool sntp = false;
    for (;;) {
        vTaskDelay(pdMS_TO_TICKS(200));
        if (stopping) {
            if (connected && send_json("status", control("shutdown"), true)) {
                for (int i = 0; i < 12 && pending(); i++)
                    vTaskDelay(pdMS_TO_TICKS(50));
                if (!pending())
                    esp_mqtt_client_disconnect(client);
            }
            stopped = true;
            vTaskDelete(NULL);
        }
        int64_t now = uptime_ms();
        if (wifi) {
            wait = 1;
            retry = 0;
            if (!sntp) {
                esp_sntp_config_t clock = ESP_NETIF_SNTP_DEFAULT_CONFIG("pool.ntp.org");
                clock.sync_cb = synchronized_time;
                sntp = esp_netif_sntp_init(&clock) == ESP_OK;
            }
            if (synced && !client && now >= next_client) {
                start_mqtt();
                next_client = now + 5000;
            }
        } else if (now >= retry && !connecting) {
            connecting = true;
            if (esp_wifi_connect() != ESP_OK)
                connecting = false;
            retry = now + wait * 1000;
            wait = wait >= 30 ? 60 : 2 * wait;
        }
        sample_t s = latest_sample();
        if (s.tick_ms > seen && (active.dht || active.rain || active.soil)) {
            seen = s.tick_ms;
            offer(&backlog, &s, active.capacity);
        }
        expire(&backlog, now, active.max_age_s);
        buffered = backlog.count;
        expired = backlog.expired;
        drops = backlog.drops;
        stack_free = uxTaskGetStackHighWaterMark(NULL);
        if (!wifi || !connected || !synced)
            continue;
        if (atomic_exchange(&announce, false)) {
            if (!send_json("meta", control(NULL), true) ||
                !send_json("status", control("connected"), true))
                announce = true;
            next_health = 0;
            continue;
        }
        // Only ESP-MQTT retries accepted messages. Bound the QoS 1 handoff separately.
        if (pending() >= 4)
            continue;
        if (now >= next_health) {
            cJSON *health = measurement(true, diagnostics(&s), now, utc_ms(), sequence + 1);
            if (send_json("diagnostics", health, false))
                sequence++;
            next_health = now + active.health_s * 1000;
        } else if (backlog.count) {
            const sample_t *head = &backlog.items[backlog.head];
            cJSON *env = measurement(false, channels(&active, head), head->tick_ms, head->utc_ms,
                                     sequence + 1);
            if (send_json("telemetry/environment", env, false)) {
                sequence++;
                remove_oldest(&backlog);
            }
        }
    }
}

void start_network(void) {
    wifi_config_t cfg = {0};
    memcpy(cfg.sta.ssid, active.ssid, strlen(active.ssid));
    memcpy(cfg.sta.password, active.wifi_password, strlen(active.wifi_password));
    cfg.sta.threshold.authmode = WIFI_AUTH_WPA2_PSK;
    wifi_init_config_t init = WIFI_INIT_CONFIG_DEFAULT();
    if (esp_netif_init() != ESP_OK || esp_event_loop_create_default() != ESP_OK ||
        !esp_netif_create_default_wifi_sta() || esp_wifi_init(&init) != ESP_OK ||
        esp_wifi_set_storage(WIFI_STORAGE_RAM) != ESP_OK ||
        esp_event_handler_register(WIFI_EVENT, WIFI_EVENT_STA_DISCONNECTED, link_event, NULL) !=
            ESP_OK ||
        esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP, link_event, NULL) != ESP_OK ||
        esp_wifi_set_mode(WIFI_MODE_STA) != ESP_OK ||
        esp_wifi_set_config(WIFI_IF_STA, &cfg) != ESP_OK || esp_wifi_start() != ESP_OK ||
        xTaskCreate(publisher, "publisher", 7168, NULL, 4, NULL) != pdPASS)
        failures++;
}
