// Frozen ABI 1 declarations from the pre-retention generated header.
#pragma once
#include <stdint.h>
#include <stddef.h>
extern uint32_t stow_blood_abi_version(void);
extern int64_t stow_blood_call(uint64_t handle, const uint8_t *req_ptr, size_t req_len, uint8_t *out_ptr, size_t out_len);
extern int64_t stow_blood_call_body(uint64_t handle, const uint8_t *req_ptr, size_t req_len, const uint8_t *body_ptr, size_t body_len, uint8_t *out_ptr, size_t out_len);
extern int32_t stow_blood_close(uint64_t handle);
extern int64_t stow_blood_get_object(uint64_t handle, const uint8_t *req_ptr, size_t req_len, uint8_t *out_ptr, size_t out_len);
extern int64_t stow_blood_get_object_range(uint64_t handle, const uint8_t *req_ptr, size_t req_len, uint8_t *out_ptr, size_t out_len);
extern uint64_t stow_blood_open(const uint8_t *kind_ptr, size_t kind_len, const uint8_t *dir_ptr, size_t dir_len);
extern uint64_t stow_blood_open_with_error(const uint8_t *kind_ptr, size_t kind_len, const uint8_t *dir_ptr, size_t dir_len, uint8_t *out_ptr, size_t out_len);
extern int32_t blood_thread_enter(void);
extern void blood_thread_leave(void);
extern int32_t blood_last_trap_code(void);
extern const char *blood_last_trap_msg(void);
extern int32_t blood_cdylib_last_trap(void);
