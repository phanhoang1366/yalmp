/* Deterministic host adapter. Include the real tasks and snapshot store so
 * private state and fault hooks can be checked without firmware test branches. */
#include <assert.h>
#include <setjmp.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "sensor_types.h"

typedef struct { float x,y,z; } ADXL345_Data_t;
typedef struct { float temperature,humidity; uint8_t valid; } DHT22_Data_t;
typedef void *TaskHandle_t, *xTaskHandle, *osThreadId_t, *osMutexId_t;
typedef int osPriority_t, HAL_StatusTypeDef, ADC_HandleTypeDef;
typedef struct { const char *name; int stack_size, priority; } osThreadAttr_t;
typedef struct { const char *name; } osMutexAttr_t;
enum { HAL_OK, HAL_ERROR, HAL_TIMEOUT, HAL_DMA_STATE_TIMEOUT,
       osPriorityLow, osPriorityBelowNormal, osPriorityNormal, osPriorityHigh };
enum { osOK=0, osFlagsWaitAny=0, osFlagsError=128, osFlagsErrorTimeout=129, osKernelReady=1 };
static int hadc1, huart1, huart6, masked, ready=1;
static uint32_t tick, waits, timeouts, failures, reads, retries, initCalls, stopAt, failAt, drains;
static const char *missing = "";
static int startupOom, disconnected, adcCycles, sent, held;
static jmp_buf stop;
void vApplicationMallocFailedHook(void);

static void *allocate(const char *name) {
    if (strcmp(missing,name)) return &ready;
    if (startupOom) vApplicationMallocFailedHook();
    return NULL;
}
#define osThreadNew(fn,arg,attr) allocate((attr)->name)
#define osMutexNew(attr) allocate((attr)->name)
#define osKernelGetState() ready
#define osMutexAcquire(...) osOK
#define osMutexRelease(...) ((void)0)
#define __disable_irq() (masked=1)
#define taskDISABLE_INTERRUPTS() __disable_irq()
#define __NOP() longjmp(stop,2)
#define Error_Handler() abort()
#define HAL_GetTick() tick
#define pdMS_TO_TICKS(t) (t)
#define osKernelGetTickCount() tick
#define osThreadFlagsClear(...) 0U
#define osThreadFlagsSet(...) ((void)0)
#define HAL_GPIO_TogglePin(...) ((void)0)
#define HAL_GPIO_ReadPin(...) 0
#define HAL_I2C_GetError(...) 0U
#define HAL_DMA_GetState(...) HAL_OK
#define HAL_DMA_Init(...) HAL_OK
#define HAL_ADC_Start_DMA(...) (adcCycles++, HAL_OK)
static int HAL_ADC_Stop_DMA(int *adc) { assert(adc==&hadc1); return HAL_OK; }
#define DHT22_Read(p) HAL_ERROR
#define xPortGetFreeHeapSize() 1234
#define xPortGetMinimumEverFreeHeapSize() 1000
#define osThreadGetStackSpace(t) 256
#define ADXL345_EnableDataReady() HAL_OK
#define ADXL345_Init() (initCalls++,disconnected ? HAL_ERROR : HAL_OK)
#define I2C1_RecoverPeripheral() HAL_OK

static void osDelay(unsigned ms) {
    tick += ms;
    if (ms == 250 && ++retries == 10) longjmp(stop,1);
    if (ms == 500) longjmp(stop,1);
}
static int osDelayUntil(unsigned next) {
    tick = next;
    if (tick > stopAt) longjmp(stop,1);
    return osOK;
}
static int HAL_UART_Transmit(int *port,const uint8_t *buf,unsigned len,int timeout) {
    if (port == &huart6) {
        assert(len >= 8 && buf[0]=='$' && timeout==100);
        sent++;
    }
    return HAL_OK;
}
static unsigned osThreadFlagsWait(unsigned mask,unsigned mode,unsigned ms) {
    assert(mode == osFlagsWaitAny);
    if (ms==5) return 1;
    assert(ms==100 && mask==1);
    if (waits==failAt+(unsigned)held && timeouts) {
        timeouts--;
        drains++;
        tick+=100;
        return osFlagsErrorTimeout;
    }
    if (waits==stopAt) longjmp(stop,1);
    waits++;
    tick+=10;
    return 1;
}
static int ADXL345_ReadXYZ(ADXL345_Data_t *a) {
    reads++;
    *a=(ADXL345_Data_t){0,0,1};
    if (waits > failAt && failures) {
        failures--;
        return HAL_ERROR;
    }
    return HAL_OK;
}

#include "freertos.c"
#include "sensor_store.c"

static void feed(uint32_t dt, float x, float y, float z) {
    tick += dt;
    Motion_Process(&(ADXL345_Data_t){x,y,z});
}
static void level(int n) {
    for (int i=0;i<n;i++) feed(10,0,0,1);
}
static void vibrating(int n) {
    for (int i=0;i<n*100;i++) feed(10,i%2 ? .12f : -.12f,0,1);
}
static void emit(void) {
    char line[SSP_MAX_FRAME_LENGTH+1];
    int len=SSP_EncodeMotion(line,sizeof line,10,&motion);
    assert(len>0);
    printf("%s",line);
}
static void nominal(void) {
    level(100); emit();
    for (int i=0;i<100;i++) feed(10,0,.5f,.8660254f);
    emit();
    feed(10,.5f,.5f,.8660254f);
    for (int i=0;i<99;i++) feed(10,0,.5f,.8660254f);
    emit();
    for (int i=0;i<4;i++) { vibrating(1); emit(); }
    for (int i=0;i<6;i++) { level(100); emit(); }
}

#ifndef REFERENCE
static void runTask(void (*fn)(void *)) {
    if (!setjmp(stop)) fn(NULL);
    assert(!masked);
}
static void checkFault(const char *name, RuntimeFault reason) {
    missing=name;
    startupOom=1;
    if (!setjmp(stop)) {
        if (reason==FAULT_STACK) vApplicationStackOverflowHook(&ready,(signed char *)1);
        else if (reason==FAULT_MALLOC) vApplicationMallocFailedHook();
        else MX_FREERTOS_Init();
        assert(reason==FAULT_NONE);
    }
    assert(runtimeFault.reason==reason && masked==(reason!=FAULT_NONE));
    if (reason==FAULT_STACK) assert(runtimeFault.detail==(uintptr_t)&ready);
    if (*name) assert(runtimeFault.allocationFailures==1);
}
static void test(const char *s, unsigned n) {
    if (!strcmp(s,"nominal")) nominal();
    else if (!strcmp(s,"timeout")) {
        failAt=50; stopAt=100; timeouts=n;
        runTask(StartTask02);
        assert(drains==n && motionStats.timeouts==n && !motionStats.valid);
        assert(motion.flags==MOT_FLAG_OVERRUN && sample_count==50);
        assert(motionStats.interruptions==1 && motionStats.discardedSamples==50);
        assert(initCalls==(n==3 ? 2U : 1U));
        assert(reads==waits+drains+initCalls);
        if (n<3) assert(motionStats.maxGapMs==10+n*100);
        emit();
        level(50);
        assert(motion.flags==MOT_FLAG_VALID && motionStats.lastSpanMs==990);
    } else if (!strcmp(s,"i2c")) {
        failAt=50; failures=n; stopAt=150+n;
        runTask(StartTask02);
        assert(motionStats.readErrors==n && motionStats.interruptions==1);
        assert(motionStats.discardedSamples==50 && motionStats.valid==1);
        assert(retries==(n==3) && motion.flags==MOT_FLAG_VALID);
    } else if (!strcmp(s,"held")) {
        failAt=49; failures=1; held=1; timeouts=1; stopAt=150;
        runTask(StartTask02);
        assert(drains==1 && motionStats.valid==1 && !motion.impact_events && initCalls==1);
        assert(motionStats.readErrors==1 && motionStats.discardedSamples==49);
    } else if (!strcmp(s,"first")) {
        timeouts=1;
        runTask(StartTask02);
        assert(!initialized && !sample_count && motion.flags==MOT_FLAG_OVERRUN);
    } else if (!strcmp(s,"outage")) {
        disconnected=1;
        runTask(StartTask02);
        assert(retries==10 && !motionStats.valid && !initialized);
        assert(motion.flags==MOT_FLAG_I2C_FAULT && motionStats.interruptions==1);
        assert(motion.timestamp_ms==0 && tick==2500);
        stopAt=tick+5000;
        runTask(StartTask03);
        assert(adcCycles==51 && environment.valid_mask==(ENV_VALID_RAIN|ENV_VALID_SOIL));
        stopAt=tick+5100;
        runTask(StartTask05);
        assert(sent==8);
    } else if (!strcmp(s,"gap")) {
        level(n);
        feed(17,0,1,0);
        assert(motion.flags==MOT_FLAG_OVERRUN && sample_count==1);
        assert(motionStats.discardedSamples==n%100);
        for (int i=0;i<99;i++) feed(10,0,1,0);
        assert(motion.flags==MOT_FLAG_VALID && motion.rms==0 && motion.peak==0);
        assert(fabsf(motion.roll-90)<.001f && !motion.impact_events);
    } else if (!strcmp(s,"step")) {
        level(50); feed(n,0,0,1); level(49);
        if (n<4) assert(motion.flags==MOT_FLAG_OVERRUN && sample_count==49);
        else assert(motion.flags==MOT_FLAG_VALID && motionStats.lastGapMs==(n>10?n:10));
    } else if (!strcmp(s,"span")) {
        feed(10,0,0,1);
        for (int i=0;i<99;i++) feed(n/99+(i<(int)(n%99)),0,0,1);
        assert(motionStats.lastSpanMs==n);
        assert(motion.flags==((n>=940 && n<=1040)?MOT_FLAG_VALID:MOT_FLAG_OVERRUN));
    } else if (!strcmp(s,"jitter")) {
        tick=UINT32_MAX-400;
        for (int i=0;i<100;i++) feed(i%2?12:8,0,0,1);
        assert(motion.flags==MOT_FLAG_VALID && motionStats.lastSpanMs==992);
        assert(motionStats.lastGapMs==12 && motion.timestamp_ms==599);
    } else if (!strcmp(s,"detector")) {
        vibrating(2);
        assert(vib_above_count==2 && !vibration_active);
        tick+=100; vibrating(1);
        assert(!vibration_active && !vibration_events);
        vibrating(2);
        assert(vibration_active && vibration_events==1);
        level(400);
        assert(vib_below_count==4);
        unsigned saved=impact_events;
        assert(saved>0);
        Motion_Interrupt(MOT_FLAG_OVERRUN);
        assert(vibration_active && !vib_below_count && motion.flags==MOT_FLAG_OVERRUN);
        assert(motion.impact_events==saved && motion.vibration_events==1);
        emit();
        level(400);
        assert(vibration_active && vibration_events==1 && impact_events==saved);
        level(100);
        assert(!vibration_active && vibration_events==1 && impact_events==saved);
    } else if (!strcmp(s,"startup")) {
        MX_FREERTOS_Init();
        assert(sensorMutexHandle && motionTaskHandle && environmentTaskHandle && telemetryTaskHandle);
        assert(!runtimeFault.missingGps && !runtimeFault.missingStatus);
        runTask(StartDefaultTask);
#if SLOPE_STACK_DIAGNOSTICS
        assert(stackMargins.motion==256 && stackMargins.heapMinimum==1000 && stackMargins.heapFree==1234);
#endif
    } else if (!strcmp(s,"optional")) {
        checkFault(n?"gpsTask":"statusTask",FAULT_NONE);
        assert(runtimeFault.missingGps==n && runtimeFault.missingStatus==!n);
    } else if (!strcmp(s,"failure")) {
        static const char *names[]={"","","sensorMutex","motionTask","environmentTask","telemetryTask","","",""};
        if (n==FAULT_KERNEL_INIT) ready=0;
        checkFault(names[n],(RuntimeFault)n);
    } else if (!strcmp(s,"null")) {
        missing="motionTask";
        if (!setjmp(stop)) { MX_FREERTOS_Init(); abort(); }
        assert(runtimeFault.reason==FAULT_MOTION_TASK && masked && !runtimeFault.allocationFailures);
    } else abort();
}
#endif

int main(int argc,char **argv) {
#ifdef REFERENCE
    nominal();
#else
    assert(argc>=2);
    test(argv[1],argc>2?(unsigned)atoi(argv[2]):0);
#endif
    return 0;
}
