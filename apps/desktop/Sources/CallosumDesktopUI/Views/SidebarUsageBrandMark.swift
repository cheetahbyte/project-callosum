import SwiftUI

// Vector artwork is compiled in so the standalone and packaged app use the same marks.
enum SidebarUsageBrandMark: Shape {
    case claudeSpark, openAIBlossom

    func path(in rect: CGRect) -> Path {
        let artwork = switch self {
        case .claudeSpark: Self.spark
        case .openAIBlossom: Self.blossom
        }
        // Fit the painted bounds, not the differently padded source artboards.
        let bounds = artwork.boundingRect
        let scale = min(rect.width / bounds.width, rect.height / bounds.height)
        return artwork.applying(CGAffineTransform(
            a: scale, b: 0, c: 0, d: scale,
            tx: rect.midX - bounds.midX * scale, ty: rect.midY - bounds.midY * scale
        ))
    }

    private static func point(_ x: CGFloat, _ y: CGFloat) -> CGPoint {
        CGPoint(x: x, y: y)
    }

    // Anthropic press kit (https://www.anthropic.com/press-kit), Claude Spark - Clay.svg.
    private static let spark = Path { path in
        path.move(to: point(18.7657, 62.4437))
        for (x, y) in [
            (37.1822, 52.1167), (37.4857, 51.2122), (37.1822, 50.7085),
            (36.2715, 50.7085), (33.1852, 50.5208), (22.6615, 50.2391),
            (13.5545, 49.8636), (4.70044, 49.3942), (2.47428, 48.9248),
            (0.399902, 46.1553), (0.602281, 44.794), (2.47428, 43.5266),
            (5.15579, 43.7613), (11.0754, 44.1837), (19.98, 44.794),
            (26.4055, 45.1695), (35.9679, 46.1553), (37.4857, 46.1553),
            (37.6881, 45.545), (37.1822, 45.1695), (36.7774, 44.794),
            (27.5692, 38.5508), (17.6021, 31.9791), (12.3908, 28.1769),
            (9.60812, 26.2524), (8.19147, 24.4686), (7.58433, 20.5256),
            (10.1141, 17.7091), (13.5545, 17.9438), (14.4146, 18.1785),
            (17.9056, 20.8542), (25.343, 26.6279), (35.0572, 33.7629),
            (36.4739, 34.9364), (37.0443, 34.5514), (37.1316, 34.2792),
            (36.4739, 33.1996), (31.212, 23.6706), (25.596, 13.9539),
            (23.0663, 9.91695), (22.4086, 7.52296),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(22.0038, 4.65957), control1: point(22.1538, 6.51831), control2: point(22.0038, 5.68714))
        for (x, y) in [
            (24.8877, 0.716544), (26.5067, 0.200195), (30.4025, 0.716544),
            (32.0215, 2.12477), (34.4501, 7.66379), (38.3458, 16.3478),
            (44.4172, 28.1769), (46.188, 31.6975), (47.1493, 34.9364),
            (47.5035, 35.9222), (48.1106, 35.9222), (48.1106, 35.3589),
            (48.6166, 28.6933), (49.5273, 20.5256), (50.438, 10.0108),
            (50.7415, 7.05356), (52.2088, 3.48605), (55.1433, 1.56148),
            (57.42, 2.64112), (59.292, 5.31674), (59.039, 7.05356),
            (57.926, 14.2824), (55.7504, 25.5952), (54.3337, 33.1996),
            (55.1433, 33.1996), (56.1046, 32.2138), (59.9497, 27.1442),
            (66.3752, 19.0704), (69.2085, 15.8784), (72.5478, 12.3579),
            (74.6728, 10.668), (78.7203, 10.668), (81.6548, 15.0804),
            (80.3394, 19.6337), (76.1906, 24.8911), (72.7502, 29.3504),
            (67.8172, 35.9595), (64.7562, 41.2734), (65.0307, 41.7118),
            (65.7681, 41.6489), (76.8989, 39.255), (82.9197, 38.1753),
            (90.1041, 36.9549), (93.3422, 38.457), (93.6963, 40.006),
            (92.4315, 43.151), (84.7411, 45.0287), (75.7353, 46.8594),
            (62.3244, 50.0164), (62.1759, 50.1358), (62.3512, 50.3958),
            (68.399, 50.9432), (70.9794, 51.084), (77.3037, 51.084),
            (89.0922, 51.9759), (92.1785, 53.9944), (93.9999, 56.4822),
            (93.6963, 58.4068), (88.9404, 60.8008), (82.5655, 59.2987),
            (67.6401, 55.7312), (62.5301, 54.4638), (61.8217, 54.4638),
            (61.8217, 54.8862), (66.0717, 59.064), (73.9139, 66.1051),
            (83.6786, 75.2116), (84.1845, 77.4648), (82.9197, 79.2485),
            (81.6042, 79.0608), (73.0032, 72.5829), (69.6639, 69.6726),
            (62.1759, 63.3356), (61.67, 63.3356), (61.67, 63.9928),
            (63.3902, 66.5276), (72.5478, 80.2812), (73.0032, 84.5059),
            (72.3454, 85.8672), (69.9675, 86.7121), (67.3871, 86.2427),
            (61.9735, 78.6852), (56.4587, 70.2359), (52.0064, 62.6315),
            (51.4687, 62.971), (48.8189, 91.2654), (47.6047, 92.7206),
            (44.7714, 93.8002), (42.3934, 92.0164), (41.1286, 89.1061),
            (42.3934, 83.3324), (43.9113, 75.8219), (45.1255, 69.8604),
            (46.2386, 62.4437), (46.9184, 59.9661), (46.8583, 59.8003),
            (46.3153, 59.8916), (40.7238, 67.5603), (32.2239, 79.0608),
            (25.4948, 86.2427), (23.8758, 86.8999), (21.0931, 85.4447),
            (21.3461, 82.863), (22.9145, 80.5629), (32.2239, 68.7338),
            (37.8399, 61.3641), (41.4594, 57.1337), (41.4242, 56.5218),
            (41.2244, 56.5048), (16.489, 72.6299), (12.0873, 73.1932),
            (10.1647, 71.4094), (10.4176, 68.4991), (11.3283, 67.5603),
            (18.7657, 62.4437),
        ] {
            path.addLine(to: point(x, y))
        }
        path.closeSubpath()
    }

    // OpenAI brand kit (https://openai.com/brand/), OAI_OpenAI-Blossom_Black.svg.
    private static let blossom = Path { path in
        path.move(to: point(508.749, 317.399))
        path.addCurve(to: point(485.389, 230.282), control1: point(516.777, 287.314), control2: point(508.991, 253.884))
        path.addCurve(to: point(398.273, 206.923), control1: point(461.788, 206.681), control2: point(428.36, 198.895))
        path.addCurve(to: point(311.148, 183.596), control1: point(376.231, 184.928), control2: point(343.39, 174.956))
        path.addCurve(to: point(247.36, 247.361), control1: point(278.906, 192.234), control2: point(255.45, 217.292))
        path.addCurve(to: point(183.595, 311.149), control1: point(217.291, 255.451), control2: point(192.233, 278.91))
        path.addCurve(to: point(206.924, 398.274), control1: point(174.957, 343.391), control2: point(184.927, 376.232))
        path.addCurve(to: point(230.284, 485.391), control1: point(198.896, 428.359), control2: point(206.683, 461.789))
        path.addCurve(to: point(317.401, 508.75), control1: point(253.885, 508.992), control2: point(287.313, 516.779))
        path.addCurve(to: point(404.525, 532.079), control1: point(339.442, 530.745), control2: point(372.286, 540.717))
        path.addCurve(to: point(468.313, 468.315), control1: point(436.767, 523.441), control2: point(460.223, 498.384))
        path.addCurve(to: point(532.078, 404.526), control1: point(498.383, 460.224), control2: point(523.44, 436.766))
        path.addCurve(to: point(508.749, 317.402), control1: point(540.716, 372.285), control2: point(530.747, 339.443))
        path.addLine(to: point(508.749, 317.399))
        path.closeSubpath()
        path.move(to: point(470.899, 244.776))
        path.addCurve(to: point(490.687, 303.412), control1: point(486.892, 260.77), control2: point(493.488, 282.601))
        path.addLine(to: point(415.577, 260.046))
        path.addCurve(to: point(405.345, 260.046), control1: point(412.411, 258.218), control2: point(408.509, 258.218))
        for (x, y) in [
            (317.401, 310.82), (317.401, 277.526),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(320.676, 271.837), control1: point(317.401, 275.191), control2: point(318.652, 273.005))
        path.addLine(to: point(387.644, 233.174))
        path.addCurve(to: point(470.901, 244.776), control1: point(414.178, 218.353), control2: point(448.346, 222.223))
        path.addLine(to: point(470.899, 244.776))
        path.closeSubpath()
        path.move(to: point(357.837, 311.144))
        for (x, y) in [
            (398.275, 334.491), (398.275, 381.185), (357.837, 404.532),
            (317.398, 381.185), (317.398, 334.491), (357.837, 311.144),
        ] {
            path.addLine(to: point(x, y))
        }
        path.closeSubpath()
        path.move(to: point(264.776, 269.693))
        path.addCurve(to: point(316.453, 203.393), control1: point(265.207, 239.305), control2: point(285.644, 211.649))
        path.addCurve(to: point(377.127, 215.573), control1: point(338.3, 197.54), control2: point(360.505, 202.744))
        path.addLine(to: point(302.014, 258.937))
        path.addCurve(to: point(296.898, 267.798), control1: point(298.848, 260.764), control2: point(296.898, 264.144))
        for (x, y) in [
            (296.898, 369.346), (268.065, 352.699),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(264.776, 347.017), control1: point(266.043, 351.531), control2: point(264.776, 349.353))
        for (x, y) in [
            (264.776, 269.691), (264.776, 269.693),
        ] {
            path.addLine(to: point(x, y))
        }
        path.closeSubpath()
        path.move(to: point(203.391, 316.454))
        path.addCurve(to: point(244.276, 269.999), control1: point(209.244, 294.608), control2: point(224.854, 277.978))
        path.addLine(to: point(244.276, 356.73))
        path.addCurve(to: point(249.392, 365.591), control1: point(244.276, 360.384), control2: point(246.226, 363.763))
        for (x, y) in [
            (337.337, 416.365), (308.503, 433.013),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(301.939, 433.02), control1: point(306.481, 434.181), control2: point(303.961, 434.188))
        path.addLine(to: point(234.971, 394.357))
        path.addCurve(to: point(203.391, 316.454), control1: point(208.868, 378.789), control2: point(195.138, 347.261))
        path.closeSubpath()
        path.move(to: point(244.775, 470.9))
        path.addCurve(to: point(224.986, 412.264), control1: point(228.781, 454.906), control2: point(222.186, 433.075))
        path.addLine(to: point(300.096, 455.63))
        path.addCurve(to: point(310.328, 455.63), control1: point(303.263, 457.457), control2: point(307.164, 457.457))
        for (x, y) in [
            (398.273, 404.856), (398.273, 438.149),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(394.997, 443.839), control1: point(398.273, 440.485), control2: point(397.022, 442.671))
        path.addLine(to: point(328.029, 482.502))
        path.addCurve(to: point(244.772, 470.9), control1: point(301.495, 497.322), control2: point(267.327, 493.452))
        path.addLine(to: point(244.775, 470.9))
        path.closeSubpath()
        path.move(to: point(450.897, 445.982))
        path.addCurve(to: point(399.22, 512.283), control1: point(450.466, 476.371), control2: point(430.029, 504.027))
        path.addCurve(to: point(338.547, 500.102), control1: point(377.373, 518.136), control2: point(355.168, 512.932))
        path.addLine(to: point(413.659, 456.738))
        path.addCurve(to: point(418.775, 447.877), control1: point(416.826, 454.911), control2: point(418.775, 451.532))
        for (x, y) in [
            (418.775, 346.329), (447.609, 362.977),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(450.897, 368.659), control1: point(449.631, 364.145), control2: point(450.897, 366.323))
        for (x, y) in [
            (450.897, 445.985), (450.897, 445.982),
        ] {
            path.addLine(to: point(x, y))
        }
        path.closeSubpath()
        path.move(to: point(512.282, 399.221))
        path.addCurve(to: point(471.397, 445.676), control1: point(506.429, 421.068), control2: point(490.819, 437.697))
        path.addLine(to: point(471.397, 358.946))
        path.addCurve(to: point(466.281, 350.085), control1: point(471.397, 355.292), control2: point(469.448, 351.912))
        for (x, y) in [
            (378.336, 299.311), (407.17, 282.663),
        ] {
            path.addLine(to: point(x, y))
        }
        path.addCurve(to: point(413.734, 282.655), control1: point(409.192, 281.495), control2: point(411.712, 281.487))
        path.addLine(to: point(480.702, 321.318))
        path.addCurve(to: point(512.282, 399.221), control1: point(506.805, 336.887), control2: point(520.536, 368.415))
        path.closeSubpath()
    }
}
