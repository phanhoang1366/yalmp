#ifndef SENSOR_STORE_H
#define SENSOR_STORE_H

#include "sensor_types.h"

void SensorStore_UpdateMotion(const MotionSnapshot_t *data);
void SensorStore_InvalidateMotion(uint8_t fault_flags);
void SensorStore_GetMotion(MotionSnapshot_t *data);
void SensorStore_UpdateEnvironment(const EnvironmentSnapshot_t *data);
void SensorStore_GetEnvironment(EnvironmentSnapshot_t *data);

#endif
