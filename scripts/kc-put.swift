// Store stdin as a generic-password Keychain item without putting the value on a command line.
// Usage: swift scripts/kc-put.swift <service> <account> <label>  (used by release-secrets.sh)
import Foundation
import Security
let a = CommandLine.arguments
guard a.count == 4 else { FileHandle.standardError.write("usage: kcput service account label\n".data(using: .utf8)!); exit(2) }
let value = FileHandle.standardInput.readDataToEndOfFile()
guard !value.isEmpty else { FileHandle.standardError.write("empty value\n".data(using: .utf8)!); exit(1) }
let base: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: a[1], kSecAttrAccount as String: a[2]]
SecItemDelete(base as CFDictionary)
var add = base
add[kSecAttrLabel as String] = a[3]
add[kSecValueData as String] = value
let st = SecItemAdd(add as CFDictionary, nil)
if st != errSecSuccess { FileHandle.standardError.write("SecItemAdd \(st)\n".data(using: .utf8)!); exit(1) }
