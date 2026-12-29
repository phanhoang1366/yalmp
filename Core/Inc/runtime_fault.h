#ifndef RUNTIME_FAULT_H
#define RUNTIME_FAULT_H

#include <stdint.h>

typedef enum {
    FAULT_NONE, FAULT_KERNEL_INIT, FAULT_SENSOR_MUTEX, FAULT_MOTION_TASK,
    FAULT_ENVIRONMENT_TASK, FAULT_TELEMETRY_TASK, FAULT_KERNEL_RETURN,
    FAULT_MALLOC, FAULT_STACK, FAULT_ASSERT, FAULT_HAL, FAULT_HARD
} RuntimeFault;

void Runtime_Fatal(RuntimeFault reason, uintptr_t detail) __attribute__((noreturn));

#endif
