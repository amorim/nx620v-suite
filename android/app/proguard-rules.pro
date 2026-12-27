# JSch loads cipher/kex/signature providers dynamically by class name
-keep class com.jcraft.jsch.** { *; }
-dontwarn com.jcraft.jsch.**
-dontwarn org.bouncycastle.**
-dontwarn java.lang.management.**
