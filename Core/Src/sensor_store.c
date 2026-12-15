#include "sensor_store.h"
#include "cmsis_os2.h"

extern osMutexId_t sensorMutexHandle;

static MotionSnapshot_t motion;
static EnvironmentSnapshot_t environment;

void SensorStore_UpdateMotion(const MotionSnapshot_t *data)
{
    if (osMutexAcquire(sensorMutexHandle, osWaitForever) == osOK)
    {
        motion = *data;
        osMutexRelease(sensorMutexHandle);
    }
}

void SensorStore_InvalidateMotion(uint8_t fault_flags)
{
    if (osMutexAcquire(sensorMutexHandle, osWaitForever) == osOK)
    {
        motion.flags = fault_flags;
        osMutexRelease(sensorMutexHandle);
    }
}

void SensorStore_GetMotion(MotionSnapshot_t *data)
{
    if (osMutexAcquire(sensorMutexHandle, osWaitForever) == osOK)
    {
        *data = motion;
        osMutexRelease(sensorMutexHandle);
    }
    else
    {
        *data = (MotionSnapshot_t){0};
    }
}

void SensorStore_UpdateEnvironment(const EnvironmentSnapshot_t *data)
{
    if (osMutexAcquire(sensorMutexHandle, osWaitForever) == osOK)
    {
        environment = *data;
        osMutexRelease(sensorMutexHandle);
    }
}

void SensorStore_GetEnvironment(EnvironmentSnapshot_t *data)
{
    if (osMutexAcquire(sensorMutexHandle, osWaitForever) == osOK)
    {
        *data = environment;
        osMutexRelease(sensorMutexHandle);
    }
    else
    {
        *data = (EnvironmentSnapshot_t){0};
    }
}
