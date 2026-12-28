// The intrinsic brand also recognizes views created in another realm.
export function isByteArray(value) {
    return ArrayBuffer.isView(value) && Reflect.get(Uint8Array.prototype, Symbol.toStringTag, value) === "Uint8Array";
}
// Use the intrinsic extent even on subclasses and Node Buffers. Detached and
// out-of-bounds views report zero, just like legitimate empty writes.
export function byteLengthOf(bytes) {
    const proto = Uint8Array.prototype;
    if (!isByteArray(bytes))
        throw new TypeError("expected a byte array");
    const length = Reflect.get(proto, "byteLength", bytes);
    if (!length)
        proto.values.call(bytes);
    return length;
}
// Borrow a fixed span before accounting or awaiting the previous operation.
// An ordinary Uint8Array view adds no payload copy.
export function byteView(bytes) {
    const length = byteLengthOf(bytes);
    const buffer = Reflect.get(Uint8Array.prototype, "buffer", bytes);
    const offset = Reflect.get(Uint8Array.prototype, "byteOffset", bytes);
    return new Uint8Array(buffer, offset, length);
}
//# sourceMappingURL=byte-view.js.map