import ImageIO
import PhotosUI
import UIKit
import UniformTypeIdentifiers

final class ComposerPhotoPicker: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private struct Photo {
        let file: URL
        let name: String
    }

    private var active: (picker: PHPickerViewController, reply: PluginReply)?

    func present(from page: UIViewController, limit: Int, reply: @escaping PluginReply) {
        guard limit > 0 else {
            reply(.failure(PluginFailure("PhotoLimit", "每条消息最多添加 8 个附件")))
            return
        }
        guard active == nil, page.viewIfLoaded?.window != nil, page.presentedViewController == nil else {
            reply(.success(nil))
            return
        }
        var configuration = PHPickerConfiguration()
        configuration.filter = .images
        configuration.selectionLimit = limit
        configuration.selection = .ordered
        configuration.preferredAssetRepresentationMode = .compatible
        let picker = PHPickerViewController(configuration: configuration)
        picker.delegate = self
        active = (picker, reply)
        page.present(picker, animated: true)
        picker.presentationController?.delegate = self
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        guard let active, active.picker === picker else { return }
        self.active = nil
        picker.dismiss(animated: true) {
            guard !results.isEmpty else {
                active.reply(.success(nil))
                return
            }
            Task { @MainActor in
                var photos: [Photo] = []
                var failures: [String] = []
                for (index, selection) in results.enumerated() {
                    let name = results.count == 1 ? "相册图片" : "相册图片 \(index + 1)"
                    switch await Self.load(selection.itemProvider, name: name) {
                    case .success(let photo):
                        photos.append(photo)
                    case .failure(let error):
                        failures.append(error.message)
                    }
                }
                if photos.isEmpty {
                    active.reply(.failure(PluginFailure("PhotoFailed", failures.first ?? "无法读取所选图片")))
                    return
                }
                var payload: [String: Any] = [
                    "action": "photos",
                    "photos": photos.map { ["path": $0.file.path, "name": $0.name] }
                ]
                if !failures.isEmpty {
                    payload["warning"] = "已跳过 \(failures.count) 张无法处理的图片"
                }
                active.reply(.success(payload))
            }
        }
    }

    func presentationControllerDidDismiss(_ controller: UIPresentationController) {
        guard let active, controller.presentedViewController === active.picker else { return }
        self.active = nil
        active.reply(.success(nil))
    }

    private static func load(_ provider: NSItemProvider, name: String) async -> Result<Photo, PluginFailure> {
        let png = provider.hasItemConformingToTypeIdentifier(UTType.png.identifier)
        if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
            let streamed: Result<Photo, PluginFailure>? = await withCheckedContinuation { continuation in
                _ = provider.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { url, _ in
                    guard let url, let cgImage = Self.thumbnailCGImage(from: url) else {
                        continuation.resume(returning: nil)
                        return
                    }
                    guard let encoded = Self.encode(UIImage(cgImage: cgImage), preferPNG: png) else {
                        continuation.resume(returning: .failure(PluginFailure("PhotoFailed", "无法读取\(name)，或图片超过 8 MiB")))
                        return
                    }
                    continuation.resume(returning: Self.persistEncoded(encoded, name: name))
                }
            }
            if let streamed {
                return streamed
            }
        }
        return await Self.loadViaUIImage(provider, name: name, preferPNG: png)
    }

    private static func loadViaUIImage(_ provider: NSItemProvider, name: String, preferPNG: Bool) async -> Result<Photo, PluginFailure> {
        return await withCheckedContinuation { continuation in
            _ = provider.loadObject(ofClass: UIImage.self) { object, _ in
                guard let image = object as? UIImage else {
                    continuation.resume(returning: .failure(PluginFailure("PhotoFailed", "无法读取\(name)")))
                    return
                }
                guard let encoded = Self.encode(image, preferPNG: preferPNG) else {
                    continuation.resume(returning: .failure(PluginFailure("PhotoFailed", "无法读取\(name)，或图片超过 8 MiB")))
                    return
                }
                continuation.resume(returning: Self.persistEncoded(encoded, name: name))
            }
        }
    }

    private static func persistEncoded(_ encoded: (data: Data, suffix: String), name: String) -> Result<Photo, PluginFailure> {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("shioji-photo-" + UUID().uuidString)
        do {
            try encoded.data.write(to: file, options: [.atomic, .completeFileProtection])
            return .success(Photo(file: file, name: name + encoded.suffix))
        } catch {
            return .failure(PluginFailure("PhotoFailed", "无法暂存\(name)"))
        }
    }

    private static func thumbnailCGImage(from url: URL) -> CGImage? {
        let maxPixels: Double = 16_000_000
        let sourceOptions: [CFString: Any] = [kCGImageSourceShouldCache: false]
        guard let source = CGImageSourceCreateWithURL(url as CFURL, sourceOptions as CFDictionary) else {
            return nil
        }
        var maxDimension = 4000
        if let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
           let width = (props[kCGImagePropertyPixelWidth] as? NSNumber)?.doubleValue,
           let height = (props[kCGImagePropertyPixelHeight] as? NSNumber)?.doubleValue,
           width > 0, height > 0 {
            let pixels = width * height
            if pixels > maxPixels {
                let scale = sqrt(maxPixels / pixels)
                maxDimension = max(1, Int(floor(max(width, height) * scale)))
            } else {
                maxDimension = max(1, Int(ceil(max(width, height))))
            }
        }
        let thumbOptions: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxDimension,
        ]
        return CGImageSourceCreateThumbnailAtIndex(source, 0, thumbOptions as CFDictionary)
    }

    static func encode(_ image: UIImage, preferPNG: Bool) -> (data: Data, suffix: String)? {
        let maxBytes = 8 << 20
        let maxPixels: Double = 16_000_000
        var candidate = image
        if let cg = image.cgImage {
            let pixels = Double(cg.width) * Double(cg.height)
            if pixels > maxPixels {
                let scale = sqrt(maxPixels / pixels)
                let size = CGSize(width: max(1, floor(Double(cg.width) * scale)), height: max(1, floor(Double(cg.height) * scale)))
                let format = UIGraphicsImageRendererFormat()
                format.scale = 1
                candidate = UIGraphicsImageRenderer(size: size, format: format).image { _ in
                    image.draw(in: CGRect(origin: .zero, size: size))
                }
            }
        }
        if preferPNG, let data = candidate.pngData(), data.count <= maxBytes {
            return (data, ".png")
        }
        for quality in [CGFloat(0.9), 0.78, 0.65, 0.5] {
            if let data = candidate.jpegData(compressionQuality: quality), data.count <= maxBytes {
                return (data, ".jpg")
            }
        }
        if let cg = candidate.cgImage {
            let size = CGSize(width: max(1, floor(Double(cg.width) * 0.5)), height: max(1, floor(Double(cg.height) * 0.5)))
            let format = UIGraphicsImageRendererFormat()
            format.scale = 1
            let smaller = UIGraphicsImageRenderer(size: size, format: format).image { _ in
                candidate.draw(in: CGRect(origin: .zero, size: size))
            }
            if let data = smaller.jpegData(compressionQuality: 0.75), data.count <= maxBytes {
                return (data, ".jpg")
            }
        }
        return nil
    }
}
